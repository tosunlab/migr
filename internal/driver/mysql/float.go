package mysql

import (
	"math"
	"strconv"
	"strings"
)

// A FLOAT or DOUBLE is rendered as the server prints it, measured on MySQL 8.0 and MariaDB 11.4,
// which agree on every value but negative zero. go-sql-driver/mysql hands the value over parsed, so
// the text is rebuilt from it the way the server's my_gcvt builds it: FLOAT to six significant
// digits (FLT_DIG), DOUBLE to the shortest digits that read back as the same value, each rounded
// half to even. With decpt the place of the decimal point among those digits, the number is written
// fixed where decpt is from -14 to 15 (DBL_DIG), or above 15 with more digits than decpt; otherwise
// as one digit, the rest after a point, and an exponent with no plus sign and no padding: 1e20,
// 1.23457e-17, 5e-324. Negative zero is -0 on MySQL and 0 on MariaDB.

// floatDigits is how many significant digits a FLOAT prints: FLT_DIG.
const floatDigits = 6

// fixedFrom and fixedThrough bound the decimal point's place for which a number is written without an exponent.
const (
	fixedFrom    = -14
	fixedThrough = 15
)

// serverFloat renders a FLOAT, at six significant digits, or a DOUBLE, at the shortest that read back, as the server prints it.
func serverFloat(v float64, single bool, variant Variant) string {
	if v == 0 {
		if math.Signbit(v) && variant == MySQL {
			return "-0"
		}

		return "0"
	}

	precision := -1
	if single {
		precision = floatDigits - 1
	}

	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(math.Abs(v), 'e', precision, 64), "e")
	digits := strings.TrimRight(strings.Replace(mantissa, ".", "", 1), "0")
	power, _ := strconv.Atoi(exponent)

	sign := ""
	if v < 0 {
		sign = "-"
	}

	return sign + placed(digits, power+1)
}

// placed writes significant digits with the decimal point decpt places in, fixed or with an exponent as my_gcvt chooses.
func placed(digits string, decpt int) string {
	switch {
	case decpt < fixedFrom || decpt > fixedThrough && len(digits) <= decpt:
		return exponential(digits, decpt)
	case decpt <= 0:
		return "0." + strings.Repeat("0", -decpt) + digits
	case decpt < len(digits):
		return digits[:decpt] + "." + digits[decpt:]
	default:
		return digits + strings.Repeat("0", decpt-len(digits))
	}
}

// exponential writes significant digits as one digit, the rest after a point, and the exponent bare.
func exponential(digits string, decpt int) string {
	head := digits[:1]
	if len(digits) > 1 {
		head += "." + digits[1:]
	}

	return head + "e" + strconv.Itoa(decpt-1)
}
