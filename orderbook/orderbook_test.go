package oderbook

import (
	"testing"
)

// resting sell order should fill fully or partially an incoming buy at or above its price
// must ensure trade is produced,price used is the resting order's price  and remaining quantities are correct on both sides
func TestApply_SimpleCross(t *testing.T) {
	s := NewState()

	// maker submits sell 10 @ $100
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "hahswercd", Side: Sell, PriceTicks: 100, Quantity: 10})

	// taker submits buy 5 @ $105
	_, trades, err := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "ajdnfieiy", Side: Buy, PriceTicks: 105, Quantity: 5})

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(trades) != 1 {
		t.Fatalf("Expected 1 trade, got %d", len(trades))
	}
	if trades[0].PriceTicks != 100 {
		t.Errorf("Expected trade price to be maker's 100, got %d", trades[0].PriceTicks)
	}
	if trades[0].Quantity != 5 {
		t.Errorf("Expected trade quantity 5, got %d", trades[0].Quantity)
	}
	if s.Asks[100][0].Quantity != 5 {
		t.Errorf("Expected resting order to have 5 quantity left, got %d", s.Asks[100][0].Quantity)
	}
}

// incoming order that does not cross the best opposite price should rest on the book untouched producing no trade
func TestApply_NoCross_RestsOnBook(t *testing.T) {
	s := NewState()

	// submit sell 10 @ $100
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "naxhcudi", Side: Sell, PriceTicks: 100, Quantity: 10})

	// submit buy 10 @ $90 too low and wont cross
	_, trades, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "aowieurs", Side: Buy, PriceTicks: 90, Quantity: 10})

	if len(trades) != 0 {
		t.Fatalf("Expected 0 trades, got %d", len(trades))
	}
	if len(s.Bids[90]) != 1 {
		t.Errorf("Expected incoming buy order to rest on book at 90")
	}
	if len(s.Asks[100]) != 1 {
		t.Errorf("Expected resting sell order to remain on book at 100")
	}
}

// large incoming order should walk through multiple price levels and multiple resting orders
// producing multiple trades until either its fully filled or the book runs out of crossable liquidity
func TestApply_WalksMultipleLevels(t *testing.T) {
	s := NewState()

	// resting sells at 100 and 105
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "vxfsyw", Side: Sell, PriceTicks: 100, Quantity: 10})
	Apply(s, Command{Type: CommandSubmit, ClientOrderID: "mxnchdue", Side: Sell, PriceTicks: 105, Quantity: 10})

	// large buy at 110 for 15 qty
	_, trades, _ := Apply(s, Command{Type: CommandSubmit, ClientOrderID: "xcdfsts", Side: Buy, PriceTicks: 110, Quantity: 15})

	if len(trades) != 2 {
		t.Fatalf("Expected 2 trades, got %d", len(trades))
	}
	if trades[0].PriceTicks != 100 || trades[0].Quantity != 10 {
		t.Errorf("First trade should clear the 100 level. Got price %d, qty %d", trades[0].PriceTicks, trades[0].Quantity)
	}
	if trades[1].PriceTicks != 105 || trades[1].Quantity != 5 {
		t.Errorf("Second trade should partially clear 105 level. Got price %d, qty %d", trades[1].PriceTicks, trades[1].Quantity)
	}

	// remove 100 level and 105 should have 5 left
	if len(s.Asks[100]) != 0 {
		t.Errorf("Expected 100 level to be completely gone")
	}
	if s.Asks[105][0].Quantity != 5 {
		t.Errorf("Expected 5 quantity left at 105")
	}
}
