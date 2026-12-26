package dtos

type APIError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details []ValidationIssue `json:"details,omitempty"`
}

type ValidationIssue struct {
	Field string `json:"field"`
	Tag   string `json:"tag"`
	Value string `json:"value,omitempty"`
}

type ErrorResponse struct {
	Error APIError `json:"error"`
}
