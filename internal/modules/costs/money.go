package costs

import (
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Amounts are kept as integers of millionths of a currency unit, so sums
// never drift as floats do (as the cloud plugins' shared money.ts does).
const scale = 1_000_000

var (
	amountText   = regexp.MustCompile(`^([+-]?)(\d{0,15})(?:\.(\d*))?$`)
	currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)
)

// parseMicros reads a decimal amount such as "12.34" or "-0.5". More than
// six decimals are rounded half away from zero; more than 15 integer
// digits are refused.
func parseMicros(s string) (int64, error) {
	m := amountText.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil || (m[2] == "" && m[3] == "") {
		return 0, errors.New("not an amount")
	}
	whole := int64(0)
	if m[2] != "" {
		whole, _ = strconv.ParseInt(m[2], 10, 64)
	}
	frac := (m[3] + "0000000")[:7]
	f, _ := strconv.ParseInt(frac[:6], 10, 64)
	n := whole*scale + f
	if frac[6] >= '5' {
		n++
	}
	if m[1] == "-" {
		n = -n
	}
	return n, nil
}

// decimal writes millionths as a decimal string with at least two
// decimals: 12340000 is "12.34", 1234567 is "1.234567".
func decimal(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	frac := strings.TrimRight(strconv.FormatInt(n%scale+scale, 10)[1:], "0")
	for len(frac) < 2 {
		frac += "0"
	}
	out := strconv.FormatInt(n/scale, 10) + "." + frac
	if neg {
		return "-" + out
	}
	return out
}

// Money is an amount in a currency, as the API shows it.
type Money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

func money(n int64, currency string) Money { return Money{Amount: decimal(n), Currency: currency} }

// scaleMicros multiplies n by num/den, rounding half away from zero.
func scaleMicros(n int64, num, den *big.Rat) int64 {
	r := new(big.Rat).SetInt64(n)
	r.Mul(r, num)
	r.Quo(r, den)
	return roundRat(r)
}

func roundRat(r *big.Rat) int64 {
	num, den := new(big.Int).Set(r.Num()), r.Denom()
	neg := num.Sign() < 0
	if neg {
		num.Neg(num)
	}
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(rem, big.NewInt(2)).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if neg {
		q.Neg(q)
	}
	return q.Int64()
}

// fraction multiplies n by a share between 0 and 1.
func fraction(n int64, share float64) int64 {
	if share <= 0 {
		return 0
	}
	if share >= 1 {
		return n
	}
	r := new(big.Rat).SetFloat64(share)
	if r == nil {
		return 0
	}
	return scaleMicros(n, r, big.NewRat(1, 1))
}
