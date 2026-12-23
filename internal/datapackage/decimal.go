package datapackage

import (
	"fmt"
	"math/big"
	"strings"
)

const (
	DecimalPrecision = 38
	DecimalScale     = 17
)

var (
	scaleFactor17 = new(big.Int).Exp(big.NewInt(10), big.NewInt(DecimalScale), nil)
	maxDec38      = new(big.Int).Sub(new(big.Int).Exp(big.NewInt(10), big.NewInt(DecimalPrecision), nil), big.NewInt(1))
	minDec38      = new(big.Int).Neg(maxDec38)
	twoPow128     = new(big.Int).Lsh(big.NewInt(1), 128)
	twoPow127     = new(big.Int).Lsh(big.NewInt(1), 127)
)

// ParseDecimal38_17 parses a numeric string into a 16-byte big-endian two's
// complement integer scaled by 10^17, matching Parquet DECIMAL(38,17).
// Empty/whitespace strings return ok=false, err=nil.
func ParseDecimal38_17(raw string) (out [16]byte, ok bool, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return out, false, nil
	}
	// Accept common thousand separators only if explicitly formatted? No: reject
	// commas to avoid masking malformed values. Trim optional leading '+'.
	r, parsed := new(big.Rat).SetString(s)
	if !parsed {
		return out, false, fmt.Errorf("숫자로 변환할 수 없습니다: %q", raw)
	}
	// Multiply by 10^17 and round half away from zero to nearest integer.
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(scaleFactor17))
	num := new(big.Int).Set(scaled.Num())
	den := new(big.Int).Set(scaled.Denom())
	neg := num.Sign() < 0
	if neg {
		num.Neg(num)
	}
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	// Round half away from zero: if 2*rem >= den, increment q.
	twiceRem := new(big.Int).Lsh(rem, 1)
	if twiceRem.Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if neg {
		q.Neg(q)
	}
	if q.Cmp(maxDec38) > 0 || q.Cmp(minDec38) < 0 {
		return out, false, fmt.Errorf("DECIMAL(38,17) 범위를 벗어났습니다: %q", raw)
	}
	return encodeInt128BE(q), true, nil
}

// encodeInt128BE encodes a signed integer within [-2^127, 2^127-1] as 16-byte
// big-endian two's complement.
func encodeInt128BE(v *big.Int) (out [16]byte) {
	u := new(big.Int).Set(v)
	if u.Sign() < 0 {
		u.Add(u, twoPow128)
	}
	u.FillBytes(out[:])
	return out
}

// FormatDecimal38_17 converts a Parquet DECIMAL(38,17) 16-byte big-endian
// two's complement value back into a normalized decimal string.
func FormatDecimal38_17(b [16]byte) string {
	v := new(big.Int).SetBytes(b[:])
	if v.Cmp(twoPow127) >= 0 {
		v.Sub(v, twoPow128)
	}
	neg := v.Sign() < 0
	if neg {
		v.Neg(v)
	}
	q, rem := new(big.Int).QuoRem(v, scaleFactor17, new(big.Int))
	sign := ""
	if neg {
		sign = "-"
	}
	if rem.Sign() == 0 {
		return sign + q.String()
	}
	frac := fmt.Sprintf("%017s", rem.String())
	frac = strings.TrimRight(frac, "0")
	return sign + q.String() + "." + frac
}
