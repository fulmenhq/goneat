package schema_test

import (
	"errors"
	"fmt"

	"github.com/fulmenhq/goneat/pkg/schema"
)

func ExampleNewValidatorFromBytesWithOptions() {
	baseURL := "https://example.invalid/s/root.json"
	root := []byte(`{"$ref":"defs.json#/definitions/count"}`)

	// First compile without supplying defs.json: compilation fails offline
	// and reports the exact resolved absolute document URI that was absent.
	_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
		BaseURL: baseURL,
	})
	var ae *schema.AdmissionError
	if errors.As(err, &ae) {
		if missing, ok := ae.MissingResourceURL(); ok {
			fmt.Println("missing:", missing)
		}
	}

	// Supply the missing document unchanged (no $id required) and compile once.
	defs := []byte(`{"definitions":{"count":{"type":"integer"}}}`)
	v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
		BaseURL: baseURL,
		Resources: []schema.Resource{
			{URL: "https://example.invalid/s/defs.json", Bytes: defs},
		},
	})
	if err != nil {
		panic("compile failed")
	}

	okRes, _ := v.Validate(7)
	badRes, _ := v.Validate("7")
	fmt.Println("7 valid:", okRes.Valid)
	fmt.Println(`"7" valid:`, badRes.Valid)

	// A missing JSON Pointer inside an admitted document is not a missing document.
	badPtrRoot := []byte(`{"$ref":"defs.json#/definitions/nonexistent"}`)
	_, ptrErr := schema.NewValidatorFromBytesWithOptions(badPtrRoot, schema.CompileOptions{
		BaseURL: baseURL,
		Resources: []schema.Resource{
			{URL: "https://example.invalid/s/defs.json", Bytes: defs},
		},
	})
	var ptrAE *schema.AdmissionError
	if errors.As(ptrErr, &ptrAE) {
		_, hasMissing := ptrAE.MissingResourceURL()
		fmt.Println("missing doc on bad pointer:", hasMissing)
	}

	// Output:
	// missing: https://example.invalid/s/defs.json
	// 7 valid: true
	// "7" valid: false
	// missing doc on bad pointer: false
}
