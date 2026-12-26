package validation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"
)

const maxJSONBodyBytes = 1 << 20

// ErrorResponse describes one JSON decoding or field validation failure.
type ErrorResponse struct {
	Field string `json:"field"`
	Tag   string `json:"tag"`
	Value string `json:"value,omitempty"`
}

// requestValidator is shared so validator can cache request struct metadata.
var requestValidator = newRequestValidator()

func newRequestValidator() *validator.Validate {
	result := validator.New()
	result.RegisterTagNameFunc(func(field reflect.StructField) string {
		name := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
		if name == "" || name == "-" {
			return field.Name
		}
		return name
	})
	if err := result.RegisterValidation("bcrypt_password", func(field validator.FieldLevel) bool {
		return len(field.Field().String()) <= 72
	}); err != nil {
		panic(err)
	}
	return result
}

// DecodeAndValidate decodes exactly one JSON value and validates its fields.
func DecodeAndValidate(request *http.Request, destination any) []ErrorResponse {
	return DecodeAndValidateLimit(request, destination, maxJSONBodyBytes)
}

// DecodeAndValidateLimit works like DecodeAndValidate with a route-specific body limit.
func DecodeAndValidateLimit(request *http.Request, destination any, maxBytes int64) []ErrorResponse {
	if maxBytes < 1 {
		return []ErrorResponse{{Field: "body", Tag: "max_bytes"}}
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maxBytes+1))
	if err != nil {
		return []ErrorResponse{{Field: "body", Tag: "invalid_json"}}
	}
	if int64(len(body)) > maxBytes {
		return []ErrorResponse{{Field: "body", Tag: "max_bytes"}}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return []ErrorResponse{{Field: "body", Tag: "invalid_json"}}
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return []ErrorResponse{{Field: "body", Tag: "invalid_json"}}
	}
	return ValidateStruct(destination)
}

// ValidateStruct checks an already-decoded request after any normalization.
func ValidateStruct(value any) []ErrorResponse {
	if err := requestValidator.Struct(value); err != nil {
		return validationErrors(err)
	}
	return nil
}

// ValidateVar checks a path or query value against a validator rule.
func ValidateVar(value any, rule string) []ErrorResponse {
	if err := requestValidator.Var(value, rule); err != nil {
		return validationErrors(err)
	}
	return nil
}

func validationErrors(err error) []ErrorResponse {
	var fieldErrors validator.ValidationErrors
	if !errors.As(err, &fieldErrors) {
		return []ErrorResponse{{Field: "body", Tag: "invalid"}}
	}

	result := make([]ErrorResponse, 0, len(fieldErrors))
	for _, fieldError := range fieldErrors {
		result = append(result, ErrorResponse{
			Field: strings.ToLower(fieldError.Field()),
			Tag:   fieldError.Tag(),
			Value: fmt.Sprint(fieldError.Param()),
		})
	}
	return result
}
