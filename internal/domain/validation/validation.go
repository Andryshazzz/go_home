package validation

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	apperrors "go_home/pkg/errors"

	"github.com/shopspring/decimal"
)

const (
	LoginMinLen      = 3
	LoginMaxLen      = 64
	EmailMaxLen      = 255
	AgeMin           = 1
	AgeMax           = 120
	BioMaxLen        = 1000
	PasswordMinLen   = 8
	PasswordMaxBytes = 72
)

var amountRe = regexp.MustCompile(`^\d{1,10}(\.\d{1,2})?$`)
var amountMax = decimal.RequireFromString("9999999999.99")

func invalid(field, reason string) error {
	return apperrors.ErrInvalidArgument.WithDetails(apperrors.FieldError{Field: field, Reason: reason})
}

func Login(raw string) (string, error) {
	login := strings.TrimSpace(raw)

	switch n := utf8.RuneCountInString(login); {
	case n < LoginMinLen:
		return "", invalid("login", "min")
	case n > LoginMaxLen:
		return "", invalid("login", "max")
	}

	return login, nil
}

func Email(raw string) (string, error) {
	email := strings.TrimSpace(raw)

	if utf8.RuneCountInString(email) > EmailMaxLen {
		return "", invalid("email", "max")
	}

	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return "", invalid("email", "email")
	}

	return email, nil
}

func Age(age int) error {
	if age < AgeMin || age > AgeMax {
		return invalid("age", "range")
	}

	return nil
}

func Bio(bio string) error {
	if utf8.RuneCountInString(bio) > BioMaxLen {
		return invalid("bio", "max")
	}

	return nil
}

func Password(password string) error {
	switch n := len(password); {
	case n < PasswordMinLen:
		return invalid("password", "min")
	case n > PasswordMaxBytes:
		return invalid("password", "max")
	}

	return nil
}

func AgeRange(minAge, maxAge int) error {
	switch {
	case minAge < AgeMin || minAge > AgeMax:
		return invalid("min_age", "range")
	case maxAge < AgeMin || maxAge > AgeMax:
		return invalid("max_age", "range")
	case maxAge < minAge:
		return invalid("max_age", "gtefield")
	}

	return nil
}

func Amount(raw string) (decimal.Decimal, error) {
	if !amountRe.MatchString(raw) {
		return decimal.Zero, invalid("amount", "format")
	}

	d, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, invalid("amount", "format")
	}
	if err := AmountValue(d); err != nil {
		return decimal.Zero, err
	}

	return d, nil
}

func AmountValue(d decimal.Decimal) error {
	if exp := d.Exponent(); exp < -2 || exp > 0 {
		return invalid("amount", "format")
	}
	if !d.IsPositive() {
		return invalid("amount", "min")
	}
	if d.GreaterThan(amountMax) {
		return invalid("amount", "max")
	}

	return nil
}
