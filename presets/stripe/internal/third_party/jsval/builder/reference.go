package builder

import (
	"errors"

	"mock/presets/stripe/internal/third_party/jsschema"
	"mock/presets/stripe/internal/third_party/jsval"
	"mock/presets/stripe/internal/third_party/pdebug"
)

func buildReferenceConstraint(_ *buildctx, r *jsval.ReferenceConstraint, s *schema.Schema) error {
	pdebug.Printf("ReferenceConstraint.buildFromSchema '%s'", s.Reference)
	if s.Reference == "" {
		return errors.New("schema does not contain a reference")
	}
	r.RefersTo(s.Reference)

	return nil
}
