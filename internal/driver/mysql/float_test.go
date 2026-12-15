package mysql

import "testing"

func TestAFloatOrDoubleIsWrittenAsTheServerPrintsIt(t *testing.T) {
	for _, c := range []struct {
		value   float64
		single  bool
		variant Variant
		want    string
	}{
		{value: 1234567, single: true, want: "1234570"},
		{value: 1234567, want: "1234567"},
		{value: float64(float32(0.000012)), single: true, want: "0.000012"},
		{value: 0.0000001, want: "0.0000001"},
		{value: 1e20, want: "1e20"},
		{value: float64(float32(1e20)), single: true, want: "1e20"},
		{value: 1e14, want: "100000000000000"},
		{value: 1e15, want: "1e15"},
		{value: 1.2345678901234567e15, want: "1234567890123456.8"},
		{value: float64(float32(1.2345678901234567e15)), single: true, want: "1.23457e15"},
		{value: 1.23456789012345e15, want: "1.23456789012345e15"},
		{value: 1.2345678901234568e17, want: "1.2345678901234568e17"},
		{value: 1e-15, want: "0.000000000000001"},
		{value: 1e-16, want: "1e-16"},
		{value: 1.2345678901234567e-15, want: "0.0000000000000012345678901234568"},
		{value: 1234565, single: true, want: "1234560"},
		{value: 1234575, single: true, want: "1234580"},
		{value: 0.30000000000000004, want: "0.30000000000000004"},
		{value: -1.5, want: "-1.5"},
		{value: 5e-324, want: "5e-324"},
		{value: 1.7976931348623157e308, want: "1.7976931348623157e308"},
		{value: float64(float32(1.17549435e-38)), single: true, want: "1.17549e-38"},
		{value: 3.14159265358979, want: "3.14159265358979"},
		{value: 0, want: "0"},
		{value: negativeZero(), variant: MySQL, want: "-0"},
		{value: negativeZero(), single: true, variant: MySQL, want: "-0"},
		{value: negativeZero(), variant: MariaDB, want: "0"},
	} {
		if got := serverFloat(c.value, c.single, c.variant); got != c.want {
			t.Errorf("serverFloat(%v, float %t, %s) = %q, want %q", c.value, c.single, c.variant, got, c.want)
		}
	}

	t.Log("Each want is what MySQL 8.0 and MariaDB 11.4 print, measured; they agree but on negative")
	t.Log("zero. strconv's 'g' wrote 1234567 as 1.234567e+06 and 0.000012 as 1.2e-05, so a migration")
	t.Log("comparing a float column's text with what it stored saw a difference that was not there.")
}

// negativeZero returns -0, which no constant expression in Go yields.
func negativeZero() float64 {
	zero := 0.0

	return -zero
}
