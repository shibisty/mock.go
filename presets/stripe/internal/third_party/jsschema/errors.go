package schema

import "mock/presets/stripe/internal/third_party/errors"

func errInvalidType(s string, v interface{}) error {
	return errors.Errorf("invalid type: expected %s, got %T", s, v)
}
