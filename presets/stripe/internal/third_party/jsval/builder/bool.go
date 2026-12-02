package builder

import (
	"mock/presets/stripe/internal/third_party/jsschema"
	"mock/presets/stripe/internal/third_party/jsval"
)

func buildBooleanConstraint(_ *buildctx, c *jsval.BooleanConstraint, s *schema.Schema) error {
	v := s.Default
	switch v.(type) {
	case bool:
		c.Default(v.(bool))
	}
	return nil
}
