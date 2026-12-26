package postgres

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/order"
	"example.com/order-service/migrations"

	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestRepository(t *testing.T) (*OrderRepository, config.DBConfig) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	admin, err := sqlx.ConnectContext(ctx, "pgx", dsn)
	require.NoError(t, err)

	t.Cleanup(func() { assert.NoError(t, admin.Close()) })

	schema := fmt.Sprintf("orders_test_%d", time.Now().UnixNano())
	_, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		assert.NoError(t, err)
	})

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "/orders_test", u.Path, "use orders_test database")

	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	cfg := config.DBConfig{
		DatabaseURL:    u.String(),
		DBMaxConns:     3,
		DBMaxIdleConns: 1,
		DBPingTimeout:  5 * time.Second,
		DBQueryTimeout: 5 * time.Second,
	}

	repo, err := NewOrderRepository(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	goose.SetBaseFS(migrations.MigrationsFS)
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpContext(ctx, repo.DB().DB, "."))
	return repo, cfg
}

func sampleOrder() order.Order {
	return order.Order{
		Items: []order.Item{
			{Name: "keyboard", Quantity: 2, Price: 500},
			{Name: "mouse", Quantity: 1, Price: 300},
		},
		TotalPrice: 1300,
		Status:     order.StatusNew,
	}
}

func TestOrderAfterReconnect(t *testing.T) {
	repo, cfg := openTestRepository(t)
	ctx := context.Background()
	empty, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, []order.Order{}, empty.Orders)

	want := sampleOrder()
	created, err := repo.CreateOrder(ctx, want)
	require.NoError(t, err)
	require.Positive(t, created.ID)
	assert.NotZero(t, created.CreatedAt)
	assert.Equal(t, order.StatusNew, created.Status)

	change, err := repo.UpdateStatus(ctx, created.ID, order.StatusNew, order.StatusProcessing)
	require.NoError(t, err)
	assert.NotZero(t, change.ChangedAt)
	assert.Equal(t, order.StatusProcessing, change.Status)
	require.NoError(t, repo.Close())

	reopened, err := NewOrderRepository(ctx, cfg)
	require.NoError(t, err)
	defer reopened.Close()

	want.ID = created.ID
	want.CreatedAt = created.CreatedAt
	want.Status = order.StatusProcessing
	want.History = []order.StatusChange{
		{Status: order.StatusNew, ChangedAt: created.CreatedAt},
		change,
	}
	got, err := reopened.GetOrderByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	list, err := reopened.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, []order.Order{want}, list.Orders)

	_, err = reopened.GetOrderByID(ctx, created.ID+1)
	assert.ErrorIs(t, err, order.ErrOrderNotFound)
}

func TestCreateOrderRollback(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()

	_, err := repo.DB().Exec(`
        ALTER TABLE history
        ADD CONSTRAINT test_status CHECK (status != 'new')
    `)
	require.NoError(t, err)

	_, err = repo.CreateOrder(ctx, sampleOrder())
	require.Error(t, err)

	orders, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
	require.NoError(t, err)

	assert.Empty(t, orders.Orders)
}

func TestUpdateStatusRollback(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()

	created, err := repo.CreateOrder(ctx, sampleOrder())
	require.NoError(t, err)

	_, err = repo.DB().Exec(`
        ALTER TABLE history
        ADD CONSTRAINT test_status CHECK (status = 'new')
    `)
	require.NoError(t, err)

	_, err = repo.UpdateStatus(ctx, created.ID, order.StatusNew, order.StatusProcessing)
	require.Error(t, err)

	got, err := repo.GetOrderByID(ctx, created.ID)
	require.NoError(t, err)

	assert.Equal(t, created, got)
}

func TestOrderConcurrentUpdateStatus(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	created, err := repo.CreateOrder(ctx, sampleOrder())
	require.NoError(t, err)

	const n = 8
	start := make(chan struct{})
	results := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := repo.UpdateStatus(ctx, created.ID, order.StatusNew, order.StatusProcessing)
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			assert.ErrorIs(t, err, order.ErrInvalidStatusTransition)
		}
	}
	assert.Equal(t, 1, successes)

	got, err := repo.GetOrderByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, order.StatusProcessing, got.Status)
	require.Len(t, got.History, 2)
	assert.Equal(t, got.Status, got.History[1].Status)
}

func TestOrderCancelled(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := repo.CreateOrder(ctx, sampleOrder())
	assert.ErrorIs(t, err, context.Canceled)

	var count int
	require.NoError(t, repo.DB().Get(&count, "SELECT count(*) FROM orders"))
	assert.Zero(t, count)
}

func TestMigrationsDownUp(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()
	db := repo.DB().DB

	version, err := goose.GetDBVersion(db)
	require.NoError(t, err)

	err = goose.DownContext(ctx, db, ".")
	require.NoError(t, err)

	downVersion, err := goose.GetDBVersion(db)
	require.NoError(t, err)
	assert.Less(t, downVersion, version)

	err = goose.UpContext(ctx, db, ".")
	require.NoError(t, err)

	upVersion, err := goose.GetDBVersion(db)
	require.NoError(t, err)
	assert.Equal(t, version, upVersion)

	_, err = repo.CreateOrder(ctx, sampleOrder())
	require.NoError(t, err)
}
