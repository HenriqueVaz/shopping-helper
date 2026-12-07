package postgres

import "testing"

func TestDecimalRejectsNonNumericText(t *testing.T) {
	if decimal(nil) != nil {
		t.Fatal("NULL should stay nil")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic for NaN")
		}
	}()
	nan := "NaN"
	decimal(&nan)
}
