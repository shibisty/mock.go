package jsval_test

import (
	"log"

	"mock/presets/stripe/internal/third_party/jsschema"
	"mock/presets/stripe/internal/third_party/jsval"
	"mock/presets/stripe/internal/third_party/jsval/builder"
)

func Example_build() {
	s, err := schema.ReadFile(`/path/to/schema.json`)
	if err != nil {
		log.Printf("failed to open schema: %s", err)
		return
	}

	b := builder.New()
	v, err := b.Build(s)
	if err != nil {
		log.Printf("failed to build validator: %s", err)
		return
	}

	var input interface{}
	if err := v.Validate(input); err != nil {
		log.Printf("validation failed: %s", err)
		return
	}
}

func Example_manual() {
	v := jsval.Object().
		AddProp(`zip`, jsval.String().RegexpString(`^\d{5}$`)).
		AddProp(`address`, jsval.String()).
		AddProp(`name`, jsval.String()).
		AddProp(`phone_number`, jsval.String().RegexpString(`^[\d-]+$`)).
		Required(`zip`, `address`, `name`)

	var input interface{}
	if err := v.Validate(input); err != nil {
		log.Printf("validation failed: %s", err)
		return
	}
}
