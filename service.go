package main

import "errors"

// Service is the business-logic layer: it validates input, enforces the
// order rules and delegates persistence to the Store. Handlers never
// touch the Store directly.
type Service struct {
	store *Store
}

func NewService(store *Store) *Service { return &Service{store: store} }

// --- Products ---

func (s *Service) CreateProduct(p Product) (Product, error) {
	if msg := validateProduct(p); msg != "" {
		return Product{}, errors.New(msg)
	}
	return s.store.CreateProduct(p)
}

func (s *Service) GetProduct(id int) (Product, error) {
	return s.store.GetProduct(id)
}

func (s *Service) ListProducts(params ListParams) ([]Product, PageMeta, error) {
	items, total, err := s.store.ListProducts(params)
	if err != nil {
		return nil, PageMeta{}, err
	}
	return items, PageMeta{Page: params.Page, PerPage: params.PerPage}.withTotal(total), nil
}

func (s *Service) UpdateProduct(id int, p Product) (Product, error) {
	if msg := validateProduct(p); msg != "" {
		return Product{}, errors.New(msg)
	}
	return s.store.UpdateProduct(id, p)
}

func (s *Service) DeleteProduct(id int) error {
	return s.store.DeleteProduct(id)
}

// --- Orders ---

func (s *Service) CreateOrder(productID, qty int) (Order, error) {
	if productID <= 0 {
		return Order{}, errors.New("product_id is required")
	}
	if qty <= 0 {
		return Order{}, errors.New("qty must be > 0")
	}
	if qty > maxQty {
		return Order{}, errors.New("qty is too large")
	}
	return s.store.CreateOrder(productID, qty)
}

func (s *Service) GetOrder(id int) (Order, error) {
	return s.store.GetOrder(id)
}

func (s *Service) ListOrders(params ListParams) ([]Order, PageMeta, error) {
	items, total, err := s.store.ListOrders(params)
	if err != nil {
		return nil, PageMeta{}, err
	}
	return items, PageMeta{Page: params.Page, PerPage: params.PerPage}.withTotal(total), nil
}

func (s *Service) SetOrderStatus(id int, status string) (Order, error) {
	if !validStatuses[status] {
		return Order{}, errors.New("invalid status: must be pending, paid, shipped or cancelled")
	}
	return s.store.SetOrderStatus(id, status)
}

// --- Dashboard ---

func (s *Service) Stats() (productCount, orderCount, revenue int, err error) {
	return s.store.Stats()
}

// DashboardLists returns everything the admin page renders, newest first.
func (s *Service) DashboardLists() ([]Product, []Order, error) {
	products, _, err := s.store.ListProducts(ListParams{Sort: "created", Page: 1, PerPage: 100})
	if err != nil {
		return nil, nil, err
	}
	orders, _, err := s.store.ListOrders(ListParams{Sort: "created", Page: 1, PerPage: 100})
	if err != nil {
		return nil, nil, err
	}
	return products, orders, nil
}

func (s *Service) Seed() error { return s.store.Seed() }
