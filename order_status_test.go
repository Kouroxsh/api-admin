package main

import (
	"strings"
	"testing"
)

// seedStockedOrder creates a product with stock 10 and an order for 2
// of it, and returns both ids. After the call the product has stock 8
// and the order is pending.
func seedStockedOrder(t *testing.T, svc *Service) (productID, orderID int) {
	t.Helper()
	p, err := svc.CreateProduct(Product{SKU: "ST-1", Name: "کالا", Price: 50000, Stock: 10})
	if err != nil {
		t.Fatalf("seed product: %v", err)
	}
	o, err := svc.CreateOrder(p.ID, 2)
	if err != nil {
		t.Fatalf("seed order: %v", err)
	}
	return p.ID, o.ID
}

func TestCancelRestoresStock(t *testing.T) {
	svc, _ := newTestServer(t)
	productID, orderID := seedStockedOrder(t, svc)
	if p, _ := svc.GetProduct(productID); p.Stock != 8 {
		t.Fatalf("expected stock 8 after order, got %d", p.Stock)
	}
	o, err := svc.SetOrderStatus(orderID, "cancelled")
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if o.Status != "cancelled" {
		t.Fatalf("expected cancelled, got %s", o.Status)
	}
	if p, _ := svc.GetProduct(productID); p.Stock != 10 {
		t.Fatalf("expected stock 10 after cancel, got %d", p.Stock)
	}
}

func TestCancelledOrderCannotChange(t *testing.T) {
	svc, _ := newTestServer(t)
	productID, orderID := seedStockedOrder(t, svc)
	if _, err := svc.SetOrderStatus(orderID, "cancelled"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	// Cancelled -> paid is rejected, and the stock stays restored
	// (no double restore).
	if _, err := svc.SetOrderStatus(orderID, "paid"); err == nil {
		t.Fatal("cancelled -> paid: expected an error")
	} else if !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("cancelled -> paid: error should name the state, got %q", err)
	}
	if o, _ := svc.GetOrder(orderID); o.Status != "cancelled" {
		t.Fatalf("expected still cancelled, got %s", o.Status)
	}
	if p, _ := svc.GetProduct(productID); p.Stock != 10 {
		t.Fatalf("expected stock 10, got %d", p.Stock)
	}
}

func TestDoubleCancelRejected(t *testing.T) {
	svc, _ := newTestServer(t)
	_, orderID := seedStockedOrder(t, svc)
	if _, err := svc.SetOrderStatus(orderID, "cancelled"); err != nil {
		t.Fatalf("first cancel: %v", err)
	}
	if _, err := svc.SetOrderStatus(orderID, "cancelled"); err == nil {
		t.Fatal("double cancel: expected an error")
	}
}

func TestShippedOrderIsTerminal(t *testing.T) {
	svc, _ := newTestServer(t)
	productID, orderID := seedStockedOrder(t, svc)
	if _, err := svc.SetOrderStatus(orderID, "paid"); err != nil {
		t.Fatalf("pay: %v", err)
	}
	if _, err := svc.SetOrderStatus(orderID, "shipped"); err != nil {
		t.Fatalf("ship: %v", err)
	}
	// Shipped -> cancelled is rejected, and the stock stays sold.
	if _, err := svc.SetOrderStatus(orderID, "cancelled"); err == nil {
		t.Fatal("shipped -> cancelled: expected an error")
	} else if !strings.Contains(err.Error(), "shipped") {
		t.Fatalf("shipped -> cancelled: error should name the state, got %q", err)
	}
	if o, _ := svc.GetOrder(orderID); o.Status != "shipped" {
		t.Fatalf("expected still shipped, got %s", o.Status)
	}
	if p, _ := svc.GetProduct(productID); p.Stock != 8 {
		t.Fatalf("expected stock 8 (not restored), got %d", p.Stock)
	}
}

func TestPaidCanShip(t *testing.T) {
	svc, _ := newTestServer(t)
	_, orderID := seedStockedOrder(t, svc)
	if o, err := svc.SetOrderStatus(orderID, "paid"); err != nil {
		t.Fatalf("pay: %v", err)
	} else if o.Status != "paid" {
		t.Fatalf("expected paid, got %s", o.Status)
	}
	if o, err := svc.SetOrderStatus(orderID, "shipped"); err != nil {
		t.Fatalf("ship: %v", err)
	} else if o.Status != "shipped" {
		t.Fatalf("expected shipped, got %s", o.Status)
	}
}

func TestPendingCannotShipDirectly(t *testing.T) {
	svc, _ := newTestServer(t)
	_, orderID := seedStockedOrder(t, svc)
	if _, err := svc.SetOrderStatus(orderID, "shipped"); err == nil {
		t.Fatal("pending -> shipped: expected an error")
	}
	if o, _ := svc.GetOrder(orderID); o.Status != "pending" {
		t.Fatalf("expected still pending, got %s", o.Status)
	}
}
