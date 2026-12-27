package order

import (
	"errors"
	"time"
)

type Status string

const (
	StatusNew        Status = "new"
	StatusProcessing Status = "processing"
	StatusCompleted  Status = "completed"
	StatusCancelled  Status = "cancelled"
)

const (
	DefaultPageLimit = 20
	MaxPageLimit     = 100
)

var (
	ErrOrderNotFound           = errors.New("order not found")
	ErrInvalidOrder            = errors.New("invalid order")
	ErrInvalidStatus           = errors.New("invalid status")
	ErrInvalidStatusTransition = errors.New("invalid status transition")
	ErrInvalidLimit            = errors.New("limit must be positive integer")
	ErrInvalidFilter           = errors.New("invalid filter parameters")
)

func (s Status) Valid() bool {
	switch s {
	case StatusNew, StatusProcessing, StatusCompleted, StatusCancelled:
		return true
	default:
		return false
	}
}

type Item struct {
	Name     string `json:"name" db:"name"`
	Quantity int    `json:"quantity" db:"quantity"`
	Price    int64  `json:"price" db:"price"`
}

type StatusChange struct {
	Status    Status    `json:"status" db:"status"`
	ChangedAt time.Time `json:"changed_at" db:"changed_at"`
}

type Order struct {
	ID         int64          `json:"id" db:"id"`
	Items      []Item         `json:"items" db:"-"`
	TotalPrice int64          `json:"total_price" db:"total_price"`
	Status     Status         `json:"status" db:"status"`
	CreatedAt  time.Time      `json:"created_at" db:"created_at"`
	History    []StatusChange `json:"-" db:"-"`
}

type CreateOrderInput struct {
	Items []Item `json:"items"`
}

type UpdateStatusInput struct {
	Status Status `json:"status"`
}

type ListOrdersCursor struct {
	LastCreatedAt time.Time
	LastID        int64
}

type Filter struct {
	Status      *Status
	CreatedFrom *time.Time
	CreatedTo   *time.Time
}

func (f1 Filter) Equal(f2 Filter) bool {
	if (f1.Status == nil) != (f2.Status == nil) {
		return false
	}
	if f1.Status != nil && *f1.Status != *f2.Status {
		return false
	}

	if (f1.CreatedFrom == nil) != (f2.CreatedFrom == nil) {
		return false
	}
	if (f1.CreatedFrom != nil) && !f1.CreatedFrom.Equal(*f2.CreatedFrom) {
		return false
	}

	if (f1.CreatedTo == nil) != (f2.CreatedTo == nil) {
		return false
	}
	if (f1.CreatedTo != nil) && !f1.CreatedTo.Equal(*f2.CreatedTo) {
		return false
	}

	return true
}

type ListOrdersParams struct {
	Limit  int
	Cursor *ListOrdersCursor
	Filter Filter
}

type ListOrdersResult struct {
	Orders     []Order
	NextCursor *ListOrdersCursor
}
