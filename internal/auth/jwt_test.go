package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestManagerIssueAndParse(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	const ttl = 15 * time.Minute

	manager, err := NewManager("01234567890123456789012345678901", ttl, "order-service")
	require.NoError(t, err)

	manager.now = func() time.Time { return now }

	token, err := manager.Issue("student")
	require.NoError(t, err)

	claims, err := manager.Parse(token)
	require.NoError(t, err)
	require.NotNil(t, claims)
	require.Equal(t, "student", claims.Subject)
	require.Equal(t, "order-service", claims.Issuer)
	require.NotNil(t, claims.IssuedAt)
	require.NotNil(t, claims.ExpiresAt)
	require.True(t, claims.IssuedAt.Time.Equal(now))
	require.True(t, claims.ExpiresAt.Time.Equal(now.Add(ttl)))

	t.Run("expired", func(t *testing.T) {
		now = now.Add(ttl)
		_, err := manager.Parse(token)
		require.ErrorIs(t, err, ErrInvalidToken)
	})
}

func TestManagerRejectsInvalidToken(t *testing.T) {
	const secret = "01234567890123456789012345678901"
	manager, err := NewManager(secret, 15*time.Minute, "order-service")
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		key    string
		issuer string
	}{
		{"wrong signature", "11234567890123456789012345678901", "order-service"},
		{"wrong issuer", secret, "another-service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other, err := NewManager(tc.key, 15*time.Minute, tc.issuer)
			require.NoError(t, err)

			token, err := other.Issue("student")
			require.NoError(t, err)

			_, err = manager.Parse(token)
			require.ErrorIs(t, err, ErrInvalidToken)
		})
	}

	t.Run("malformed", func(t *testing.T) {
		_, err := manager.Parse("invalid-token")
		require.ErrorIs(t, err, ErrInvalidToken)
	})
}

func TestManagerRejectsEmptySubject(t *testing.T) {
	manager, err := NewManager("01234567890123456789012345678901", 15*time.Minute, "order-service")
	require.NoError(t, err)

	_, err = manager.Issue("")
	require.Error(t, err)
}
