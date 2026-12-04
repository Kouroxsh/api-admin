package main

import (
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

// Store is the SQLite-backed data layer. All SQL lives here; callers use
// the Service for validation and business rules.
type Store struct {
	db *sql.DB
}

// OpenStore opens (creating if needed) the SQLite database at dsn and
// applies the schema.
func OpenStore(dsn string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single connection: keeps :memory: databases usable and avoids
	// SQLite locking surprises in a demo-sized app.
	db.SetMaxOpenConns(1)
	// Foreign keys are off by default in SQLite: without this, deleting
	// a product would silently orphan its orders.
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

const schema = `
CREATE TABLE IF NOT EXISTS products (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	sku        TEXT NOT NULL UNIQUE,
	name       TEXT NOT NULL,
	price      INTEGER NOT NULL CHECK (price > 0),
	stock      INTEGER NOT NULL CHECK (stock >= 0),
	created_at DATETIME NOT NULL DEFAULT (datetime('now'))
);
CREATE TABLE IF NOT EXISTS orders (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	product_id INTEGER NOT NULL REFERENCES products(id) ON DELETE RESTRICT,
	qty        INTEGER NOT NULL CHECK (qty > 0),
	total      INTEGER NOT NULL,
	status     TEXT NOT NULL DEFAULT 'pending',
	created_at DATETIME NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_orders_product ON orders(product_id);
CREATE INDEX IF NOT EXISTS idx_products_created ON products(created_at);
CREATE INDEX IF NOT EXISTS idx_orders_created ON orders(created_at);
`

// --- Products ---

// isConstraintErr reports whether err is a SQLite constraint failure
// of the given kind ("UNIQUE constraint" / "FOREIGN KEY constraint").
func isConstraintErr(err error, kind string) bool {
	return err != nil && strings.Contains(err.Error(), kind)
}

func (s *Store) CreateProduct(p Product) (Product, error) {
	res, err := s.db.Exec(
		`INSERT INTO products (sku, name, price, stock) VALUES (?, ?, ?, ?)`,
		p.SKU, p.Name, p.Price, p.Stock,
	)
	if err != nil {
		if isConstraintErr(err, "UNIQUE constraint") {
			return Product{}, ErrDuplicateSKU
		}
		return Product{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Product{}, err
	}
	p.ID = int(id)
	return p, nil
}

func (s *Store) GetProduct(id int) (Product, error) {
	var p Product
	err := s.db.QueryRow(
		`SELECT id, sku, name, price, stock, created_at FROM products WHERE id = ?`, id,
	).Scan(&p.ID, &p.SKU, &p.Name, &p.Price, &p.Stock, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return Product{}, ErrNotFound
	}
	return p, err
}

// escapeLike escapes the LIKE wildcards in a user search term so they
// are matched literally.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	s = strings.ReplaceAll(s, "_", `\_`)
	return s
}

// productSort maps the public ?sort= values to ORDER BY fragments.
// The map is the allowlist: anything else falls back to "created".
var productSort = map[string]string{
	"name":    "name COLLATE NOCASE ASC, id ASC",
	"price":   "price ASC, id ASC",
	"created": "created_at DESC, id DESC",
}

func (s *Store) ListProducts(params ListParams) ([]Product, int, error) {
	orderBy, ok := productSort[params.Sort]
	if !ok {
		orderBy = productSort["created"]
	}
	var where strings.Builder
	var args []any
	if params.Query != "" {
		// LIKE on lower() keeps the search case-insensitive for ASCII and
		// leaves Persian text (which has no case) untouched. The pattern
		// escapes %, _ and \ first, so a search for "%" matches a literal
		// percent instead of every row.
		where.WriteString(`WHERE lower(name) LIKE ? ESCAPE '\' OR lower(sku) LIKE ? ESCAPE '\'`)
		like := "%" + escapeLike(strings.ToLower(params.Query)) + "%"
		args = append(args, like, like)
	}
	var total int
	countSQL := `SELECT COUNT(*) FROM products ` + where.String()
	if err := s.db.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := (params.Page - 1) * params.PerPage
	rows, err := s.db.Query(
		`SELECT id, sku, name, price, stock, created_at FROM products `+where.String()+
			` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(args, params.PerPage, offset)...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.SKU, &p.Name, &p.Price, &p.Stock, &p.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateProduct(id int, p Product) (Product, error) {
	res, err := s.db.Exec(
		`UPDATE products SET sku = ?, name = ?, price = ?, stock = ? WHERE id = ?`,
		p.SKU, p.Name, p.Price, p.Stock, id,
	)
	if err != nil {
		if isConstraintErr(err, "UNIQUE constraint") {
			return Product{}, ErrDuplicateSKU
		}
		return Product{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Product{}, err
	}
	if n == 0 {
		return Product{}, ErrNotFound
	}
	p.ID = id
	return p, nil
}

func (s *Store) DeleteProduct(id int) error {
	res, err := s.db.Exec(`DELETE FROM products WHERE id = ?`, id)
	if err != nil {
		if isConstraintErr(err, "FOREIGN KEY constraint") {
			return ErrProductHasOrders
		}
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Orders ---

// CreateOrder checks the product, computes the total from the current
// price and decrements stock, all in one transaction so a failed order
// can never leave stock half-updated.
func (s *Store) CreateOrder(productID, qty int) (Order, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Order{}, err
	}
	defer tx.Rollback()

	var price, stock int
	err = tx.QueryRow(
		`SELECT price, stock FROM products WHERE id = ?`, productID,
	).Scan(&price, &stock)
	if err == sql.ErrNoRows {
		return Order{}, fmt.Errorf("product not found")
	}
	if err != nil {
		return Order{}, err
	}
	if qty <= 0 {
		return Order{}, fmt.Errorf("qty must be > 0")
	}
	if stock < qty {
		return Order{}, fmt.Errorf("not enough stock: have %d, want %d", stock, qty)
	}
	if _, err := tx.Exec(
		`UPDATE products SET stock = stock - ? WHERE id = ?`, qty, productID,
	); err != nil {
		return Order{}, err
	}
	res, err := tx.Exec(
		`INSERT INTO orders (product_id, qty, total, status) VALUES (?, ?, ?, 'pending')`,
		productID, qty, price*qty,
	)
	if err != nil {
		return Order{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Order{}, err
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	return Order{ID: int(id), ProductID: productID, Qty: qty, Total: price * qty, Status: "pending"}, nil
}

func (s *Store) GetOrder(id int) (Order, error) {
	var o Order
	err := s.db.QueryRow(
		`SELECT id, product_id, qty, total, status, created_at FROM orders WHERE id = ?`, id,
	).Scan(&o.ID, &o.ProductID, &o.Qty, &o.Total, &o.Status, &o.CreatedAt)
	if err == sql.ErrNoRows {
		return Order{}, ErrNotFound
	}
	return o, err
}

var orderSort = map[string]string{
	"total":   "total DESC, id DESC",
	"created": "created_at DESC, id DESC",
}

func (s *Store) ListOrders(params ListParams) ([]Order, int, error) {
	orderBy, ok := orderSort[params.Sort]
	if !ok {
		orderBy = orderSort["created"]
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM orders`).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := (params.Page - 1) * params.PerPage
	rows, err := s.db.Query(
		`SELECT id, product_id, qty, total, status, created_at FROM orders ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		params.PerPage, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.ProductID, &o.Qty, &o.Total, &o.Status, &o.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// allowedTransitions is the order state machine: an order moves
// forward pending -> paid -> shipped, and can be cancelled from
// pending or paid. shipped and cancelled are terminal — nothing
// moves out of them, including back to the same status.
var allowedTransitions = map[string]map[string]bool{
	"pending":   {"paid": true, "cancelled": true},
	"paid":      {"shipped": true, "cancelled": true},
	"shipped":   {},
	"cancelled": {},
}

// SetOrderStatus moves an order to a new status, enforcing the state
// machine, and restores the product's stock when an order is
// cancelled. Everything happens in one transaction, so stock and
// status can never disagree.
func (s *Store) SetOrderStatus(id int, status string) (Order, error) {
	if !validStatuses[status] {
		return Order{}, fmt.Errorf("invalid status: must be pending, paid, shipped or cancelled")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Order{}, err
	}
	defer tx.Rollback()

	var cur string
	var productID, qty int
	err = tx.QueryRow(
		`SELECT product_id, qty, status FROM orders WHERE id = ?`, id,
	).Scan(&productID, &qty, &cur)
	if err == sql.ErrNoRows {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, err
	}
	if !allowedTransitions[cur][status] {
		if cur == "shipped" || cur == "cancelled" {
			return Order{}, fmt.Errorf("order is %s, status cannot change", cur)
		}
		return Order{}, fmt.Errorf("cannot change order status from %s to %s", cur, status)
	}
	if status == "cancelled" {
		// The stock was decremented when the order was created;
		// cancelling gives it back.
		if _, err := tx.Exec(
			`UPDATE products SET stock = stock + ? WHERE id = ?`, qty, productID,
		); err != nil {
			return Order{}, err
		}
	}
	if _, err := tx.Exec(
		`UPDATE orders SET status = ? WHERE id = ?`, status, id,
	); err != nil {
		return Order{}, err
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	return s.GetOrder(id)
}

// Stats returns the numbers shown on the admin dashboard.
func (s *Store) Stats() (productCount, orderCount, revenue int, err error) {
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM products`).Scan(&productCount); err != nil {
		return 0, 0, 0, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM orders`).Scan(&orderCount); err != nil {
		return 0, 0, 0, err
	}
	// COALESCE because SUM over zero rows is NULL.
	if err := s.db.QueryRow(
		`SELECT COALESCE(SUM(total), 0) FROM orders WHERE status != 'cancelled'`,
	).Scan(&revenue); err != nil {
		return 0, 0, 0, err
	}
	return productCount, orderCount, revenue, nil
}

// Seed fills an empty database with a few demo rows so the dashboard is
// not empty on first run. It is a no-op once products exist.
func (s *Store) Seed() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM products`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	p1, err := s.CreateProduct(Product{SKU: "KB-001", Name: "کیبورد مکانیکی", Price: 2850000, Stock: 12})
	if err != nil {
		return err
	}
	p2, err := s.CreateProduct(Product{SKU: "MS-002", Name: "ماوس بی‌سیم", Price: 950000, Stock: 30})
	if err != nil {
		return err
	}
	if _, err := s.CreateProduct(Product{SKU: "MN-003", Name: "مانیتور ۲۴ اینچ", Price: 7400000, Stock: 5}); err != nil {
		return err
	}
	o1, err := s.CreateOrder(p1.ID, 2)
	if err != nil {
		return err
	}
	if _, err := s.SetOrderStatus(o1.ID, "paid"); err != nil {
		return err
	}
	_, err = s.CreateOrder(p2.ID, 1)
	return err
}
