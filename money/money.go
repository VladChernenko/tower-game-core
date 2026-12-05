// Package money represents currency amounts as an integer number of cents.
package money

import (
	"errors"
	"fmt"
	"strconv"
)

// Money is an amount in cents (1/100 of a currency unit).
type Money int64

var ErrInvalidFormat = errors.New("money: amount must look like \"12.50\"")

// maxIntDigits keeps parsed values far below the int64 limit.
const maxIntDigits = 15

// Parse converts a decimal string with exactly two fractional digits,
// such as "12.50", into Money. Signs, exponents and other precisions are rejected.
func Parse(s string) (Money, error) {
	dot := len(s) - 3
	if dot < 1 || dot > maxIntDigits || s[dot] != '.' {
		return 0, fmt.Errorf("%w: %q", ErrInvalidFormat, s)
	}
	if !allDigits(s[:dot]) || !allDigits(s[dot+1:]) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidFormat, s)
	}
	units, err := strconv.ParseInt(s[:dot], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", ErrInvalidFormat, s)
	}
	cents, _ := strconv.ParseInt(s[dot+1:], 10, 64)
	return Money(units*100 + cents), nil
}

// MustParse is Parse for constants and tests; it panics on invalid input.
func MustParse(s string) Money {
	m, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return m
}

// String formats the amount as "12.50".
func (m Money) String() string {
	sign := ""
	v := int64(m)
	if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
