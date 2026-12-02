package main

import (
	"errors"
	"strings"
	"time"
)

// Product is a sellable item in the shop.
type Product struct {
	ID        int       `json:"id"`
	SKU       string    `json:"sku"`
	Name      string    `json:"name"`
	Price     int       `json:"price"` // price in Toman
	Stock     int       `json:"stock"`
	CreatedAt time.Time `json:"-"`
}

// Order is a customer order for one product.
type Order struct {
	ID        int       `json:"id"`
	ProductID int       `json:"product_id"`
	Qty       int       `json:"qty"`
	Total     int       `json:"total"`  // Price * Qty, in Toman
	Status    string    `json:"status"` // pending | paid | shipped | cancelled
	CreatedAt time.Time `json:"-"`
}

// Valid order statuses.
var validStatuses = map[string]bool{
	"pending":   true,
	"paid":      true,
	"shipped":   true,
	"cancelled": true,
}

// ErrNotFound is returned when a row with the requested id does not exist.
var ErrNotFound = errors.New("not found")

// ErrDuplicateSKU is returned when a product SKU is already taken.
var ErrDuplicateSKU = errors.New("sku already exists")

// ErrProductHasOrders is returned when a product cannot be deleted
// because orders still reference it.
var ErrProductHasOrders = errors.New("product has existing orders")

// Upper bounds keep price * qty inside int64: a total can never overflow
// (maxPrice * maxQty is far below math.MaxInt64).
const maxPrice = 1000000000000 // 1e12 Toman
const maxQty = 1000000

// ListParams carries the query-string options shared by the list endpoints.
type ListParams struct {
	Query   string // substring search on name / SKU (products only)
	Sort    string // sort key, validated against the store allowlist
	Page    int    // 1-based
	PerPage int
}

// PageMeta is returned next to list results so clients can paginate.
type PageMeta struct {
	Page    int `json:"page"`
	PerPage int `json:"per_page"`
	Total   int `json:"total"`
	Pages   int `json:"pages"`
}

func (m PageMeta) withTotal(total int) PageMeta {
	m.Total = total
	if m.PerPage > 0 {
		m.Pages = (total + m.PerPage - 1) / m.PerPage
	}
	return m
}

func validateProduct(p Product) string {
	if strings.TrimSpace(p.SKU) == "" {
		return "sku is required"
	}
	if strings.TrimSpace(p.Name) == "" {
		return "name is required"
	}
	if p.Price <= 0 {
		return "price must be > 0"
	}
	if p.Price > maxPrice {
		return "price is too large"
	}
	if p.Stock < 0 {
		return "stock must be >= 0"
	}
	return ""
}
