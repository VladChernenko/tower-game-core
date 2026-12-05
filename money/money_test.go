package money

import (
	"errors"
	"testing"
)

func TestParse(t *testing.T) {
	valid := map[string]Money{
		"0.10":               10,
		"12.50":              1250,
		"1000.00":            100000,
		"0.00":               0,
		"007.05":             705,
		"999999999999999.99": 99999999999999999,
	}
	for in, want := range valid {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %d, %v; want %d", in, got, err, want)
		}
		if err == nil && in[0] != '0' && got.String() != in {
			t.Errorf("String() = %q, want %q", got.String(), in)
		}
	}

	invalid := []string{
		"", "1", "12", "12.5", "12.505", ".50", "12.", "-1.00", "+1.00",
		"1e2", " 1.00", "1.00 ", "1,00", "1.0a", "abc", "1000000000000000.00",
	}
	for _, in := range invalid {
		if _, err := Parse(in); !errors.Is(err, ErrInvalidFormat) {
			t.Errorf("Parse(%q) error = %v, want ErrInvalidFormat", in, err)
		}
	}
}

func TestString(t *testing.T) {
	cases := map[Money]string{0: "0.00", 5: "0.05", 1940: "19.40", -250: "-2.50"}
	for m, want := range cases {
		if got := m.String(); got != want {
			t.Errorf("Money(%d).String() = %q, want %q", int64(m), got, want)
		}
	}
}
