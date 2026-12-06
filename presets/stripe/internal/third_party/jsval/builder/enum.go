//lint:file-ignore U1000 vendored from upstream; kept as is

package builder

import (
	"mock/presets/stripe/internal/third_party/jsschema"
	"mock/presets/stripe/internal/third_party/jsval"
)

func buildEnumConstraint(_ *buildctx, c *jsval.EnumConstraint, s *schema.Schema) error {
	l := make([]interface{}, len(s.Enum))
	copy(l, s.Enum)
	c.Enum(l)
	return nil
}
