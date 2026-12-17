package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

const (
	httpMaxRequestBody  = 1 << 20 // 1 MiB
	httpMaxResponseBody = 8 << 20 // 8 MiB
	httpMaxMessages     = 128
)

type httpChatRequest struct {
	model  string
	stream bool
	raw    []byte
}

type httpFail struct {
	status  int
	code    string
	message string
}

func httpInvalidJSON() *httpFail {
	return &httpFail{
		status:  http.StatusBadRequest,
		code:    "invalid_json",
		message: "Request body is not valid JSON.",
	}
}

func httpReadChatRequest(w http.ResponseWriter, r *http.Request) (httpChatRequest, *httpFail) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusUnsupportedMediaType,
			code:    "unsupported_media_type",
			message: "Content-Type must be application/json.",
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, httpMaxRequestBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return httpChatRequest{}, &httpFail{
				status:  http.StatusRequestEntityTooLarge,
				code:    "request_too_large",
				message: "Request body is too large.",
			}
		}
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_request",
			message: "Could not read request body.",
		}
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_request",
			message: "Request body is required.",
		}
	}
	req, fail := httpParseChatRequest(body)
	if fail != nil {
		return httpChatRequest{}, fail
	}
	req.raw = body
	return req, nil
}

func httpParseChatRequest(body []byte) (httpChatRequest, *httpFail) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return httpChatRequest{}, httpInvalidJSON()
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return httpChatRequest{}, httpInvalidJSON()
	}

	for key := range obj {
		if key == "tools" {
			if !httpEmptyToolsArray(obj[key]) {
				return httpChatRequest{}, &httpFail{
					status:  http.StatusBadRequest,
					code:    "unsupported_feature",
					message: "Tools are not supported.",
				}
			}
			continue
		}
		if httpToolField(key) {
			return httpChatRequest{}, &httpFail{
				status:  http.StatusBadRequest,
				code:    "unsupported_feature",
				message: "Tools are not supported.",
			}
		}
		if !httpAllowedChatField(key) {
			return httpChatRequest{}, &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "Unknown field in request body.",
			}
		}
	}

	rawModel, ok := obj["model"]
	if !ok || httpIsNull(rawModel) {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "missing_model",
			message: "The model field is required.",
		}
	}
	var model string
	if err := json.Unmarshal(rawModel, &model); err != nil || !httpValidModelName(model) {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_model",
			message: "The model field must be a non-empty string.",
		}
	}

	var stream bool
	if raw, ok := obj["stream"]; ok {
		if httpIsNull(raw) {
			return httpChatRequest{}, &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "The stream field must be a boolean.",
			}
		}
		value, fail := httpParseBool(raw, "stream")
		if fail != nil {
			return httpChatRequest{}, fail
		}
		stream = value
	}

	rawMessages, ok := obj["messages"]
	if !ok || httpIsNull(rawMessages) {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "missing_messages",
			message: "The messages field is required.",
		}
	}
	var messages []json.RawMessage
	if err := json.Unmarshal(rawMessages, &messages); err != nil {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "The messages field must be an array.",
		}
	}
	if len(messages) == 0 {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "The messages field must not be empty.",
		}
	}
	if len(messages) > httpMaxMessages {
		return httpChatRequest{}, &httpFail{
			status:  http.StatusBadRequest,
			code:    "too_many_messages",
			message: "Too many messages.",
		}
	}
	for _, raw := range messages {
		if fail := httpValidateMessage(raw); fail != nil {
			return httpChatRequest{}, fail
		}
	}

	if fail := httpValidateOptionalFields(obj, stream); fail != nil {
		return httpChatRequest{}, fail
	}

	return httpChatRequest{model: model, stream: stream}, nil
}

func httpAllowedChatField(key string) bool {
	switch key {
	case "model", "messages", "stream", "stream_options", "temperature", "top_p",
		"max_tokens", "max_completion_tokens", "stop", "presence_penalty",
		"frequency_penalty", "n", "seed", "user", "logprobs", "top_logprobs":
		return true
	}
	return false
}

func httpToolField(key string) bool {
	switch key {
	case "functions", "tool_choice", "function_call", "parallel_tool_calls":
		return true
	}
	return false
}

// httpEmptyToolsArray accepts an absent/empty tools list, which some clients
// send when no tool is enabled. Any actual tool definition stays rejected.
func httpEmptyToolsArray(raw json.RawMessage) bool {
	if httpIsNull(raw) {
		return true
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return false
	}
	return len(items) == 0
}

func httpIsNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func httpParseBool(raw json.RawMessage, name string) (bool, *httpFail) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("true")) {
		return true, nil
	}
	if bytes.Equal(trimmed, []byte("false")) {
		return false, nil
	}
	return false, &httpFail{
		status:  http.StatusBadRequest,
		code:    "invalid_request",
		message: "The " + name + " field must be a boolean.",
	}
}

func httpParseInteger(raw json.RawMessage, name string) (int64, *httpFail) {
	trimmed := bytes.TrimSpace(raw)
	invalid := &httpFail{
		status:  http.StatusBadRequest,
		code:    "invalid_request",
		message: "The " + name + " field must be an integer.",
	}
	if len(trimmed) == 0 {
		return 0, invalid
	}
	if trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9') {
		return 0, invalid
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return 0, invalid
	}
	text := number.String()
	if strings.ContainsAny(text, ".eE") {
		return 0, invalid
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, invalid
	}
	return value, nil
}

func httpValidateNumber(raw json.RawMessage, name string, min, max float64) *httpFail {
	trimmed := bytes.TrimSpace(raw)
	invalid := &httpFail{
		status:  http.StatusBadRequest,
		code:    "invalid_request",
		message: "The " + name + " field must be a number.",
	}
	if len(trimmed) == 0 {
		return invalid
	}
	if trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9') {
		return invalid
	}
	var value float64
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return invalid
	}
	if value < min || value > max {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_request",
			message: "The " + name + " field is out of range.",
		}
	}
	return nil
}

func httpValidateOptionalFields(obj map[string]json.RawMessage, stream bool) *httpFail {
	if raw, ok := obj["temperature"]; ok && !httpIsNull(raw) {
		if fail := httpValidateNumber(raw, "temperature", 0, 2); fail != nil {
			return fail
		}
	}
	if raw, ok := obj["top_p"]; ok && !httpIsNull(raw) {
		if fail := httpValidateNumber(raw, "top_p", 0, 1); fail != nil {
			return fail
		}
	}
	if raw, ok := obj["presence_penalty"]; ok && !httpIsNull(raw) {
		if fail := httpValidateNumber(raw, "presence_penalty", -2, 2); fail != nil {
			return fail
		}
	}
	if raw, ok := obj["frequency_penalty"]; ok && !httpIsNull(raw) {
		if fail := httpValidateNumber(raw, "frequency_penalty", -2, 2); fail != nil {
			return fail
		}
	}
	for _, name := range []string{"max_tokens", "max_completion_tokens"} {
		if raw, ok := obj[name]; ok && !httpIsNull(raw) {
			value, fail := httpParseInteger(raw, name)
			if fail != nil {
				return fail
			}
			if value < 1 {
				return &httpFail{
					status:  http.StatusBadRequest,
					code:    "invalid_request",
					message: "The " + name + " field must be a positive integer.",
				}
			}
		}
	}
	if raw, ok := obj["n"]; ok && !httpIsNull(raw) {
		value, fail := httpParseInteger(raw, "n")
		if fail != nil {
			return fail
		}
		if value < 1 {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "The n field must be a positive integer.",
			}
		}
		if value != 1 {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "unsupported_feature",
				message: "Only n=1 is supported.",
			}
		}
	}
	if raw, ok := obj["seed"]; ok && !httpIsNull(raw) {
		if _, fail := httpParseInteger(raw, "seed"); fail != nil {
			return fail
		}
	}
	if raw, ok := obj["logprobs"]; ok && !httpIsNull(raw) {
		value, fail := httpParseBool(raw, "logprobs")
		if fail != nil {
			return fail
		}
		if value {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "unsupported_feature",
				message: "Log probabilities are not supported.",
			}
		}
	}
	if raw, ok := obj["top_logprobs"]; ok && !httpIsNull(raw) {
		value, fail := httpParseInteger(raw, "top_logprobs")
		if fail != nil {
			return fail
		}
		if value != 0 {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "unsupported_feature",
				message: "Log probabilities are not supported.",
			}
		}
	}
	if raw, ok := obj["user"]; ok && !httpIsNull(raw) {
		var user string
		if err := json.Unmarshal(raw, &user); err != nil || len(user) > 256 {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "The user field must be a string.",
			}
		}
	}
	if raw, ok := obj["stop"]; ok && !httpIsNull(raw) {
		if fail := httpValidateStop(raw); fail != nil {
			return fail
		}
	}
	if raw, ok := obj["stream_options"]; ok && !httpIsNull(raw) {
		if fail := httpValidateStreamOptions(raw, stream); fail != nil {
			return fail
		}
	}
	return nil
}

func httpValidateStop(raw json.RawMessage) *httpFail {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "The stop field must be a string or an array of strings.",
			}
		}
		return nil
	}
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_request",
			message: "The stop field must be a string or an array of strings.",
		}
	}
	var stops []string
	if err := json.Unmarshal(trimmed, &stops); err != nil || len(stops) > 4 {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_request",
			message: "The stop field must be a string or up to 4 strings.",
		}
	}
	return nil
}

func httpValidateStreamOptions(raw json.RawMessage, stream bool) *httpFail {
	var opts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &opts); err != nil || opts == nil {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_request",
			message: "The stream_options field must be an object.",
		}
	}
	for key := range opts {
		if key != "include_usage" {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "Unknown stream_options field.",
			}
		}
	}
	if valueRaw, ok := opts["include_usage"]; ok && !httpIsNull(valueRaw) {
		value, fail := httpParseBool(valueRaw, "stream_options.include_usage")
		if fail != nil {
			return fail
		}
		if value && !stream {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_request",
				message: "stream_options.include_usage requires stream=true.",
			}
		}
	}
	return nil
}

func httpValidateMessage(raw json.RawMessage) *httpFail {
	var message map[string]json.RawMessage
	if err := json.Unmarshal(raw, &message); err != nil || message == nil {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Each message must be an object.",
		}
	}
	for key := range message {
		switch key {
		case "role", "content", "name":
		case "tool_calls", "function_call", "tool_call_id":
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "unsupported_feature",
				message: "Tool messages are not supported.",
			}
		default:
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Unknown field in message.",
			}
		}
	}
	rawRole, ok := message["role"]
	if !ok || httpIsNull(rawRole) {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message role is required.",
		}
	}
	var role string
	if err := json.Unmarshal(rawRole, &role); err != nil {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message role is not supported.",
		}
	}
	if role == "tool" || role == "function" {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "unsupported_feature",
			message: "Tool messages are not supported.",
		}
	}
	switch role {
	case "system", "developer", "user", "assistant":
	default:
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message role is not supported.",
		}
	}
	rawContent, ok := message["content"]
	if !ok {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message content is required.",
		}
	}
	if fail := httpValidateContent(rawContent); fail != nil {
		return fail
	}
	if rawName, ok := message["name"]; ok && !httpIsNull(rawName) {
		var name string
		if err := json.Unmarshal(rawName, &name); err != nil || name == "" || len(name) > 128 {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Message name must be a non-empty string.",
			}
		}
	}
	return nil
}

func httpValidateContent(raw json.RawMessage) *httpFail {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message content is required.",
		}
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Message content must be a string or an array of text parts.",
			}
		}
		return nil
	}
	if trimmed[0] != '[' {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message content must be a string or an array of text parts.",
		}
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(trimmed, &parts); err != nil || len(parts) == 0 {
		return &httpFail{
			status:  http.StatusBadRequest,
			code:    "invalid_messages",
			message: "Message content must be a non-empty array of text parts.",
		}
	}
	for _, rawPart := range parts {
		var part map[string]json.RawMessage
		if err := json.Unmarshal(rawPart, &part); err != nil || part == nil {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Each content part must be an object.",
			}
		}
		for key := range part {
			if key != "type" && key != "text" {
				return &httpFail{
					status:  http.StatusBadRequest,
					code:    "unsupported_feature",
					message: "Only text content parts are supported.",
				}
			}
		}
		rawType, ok := part["type"]
		if !ok || httpIsNull(rawType) {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Content part type is required.",
			}
		}
		var partType string
		if err := json.Unmarshal(rawType, &partType); err != nil {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Content part type is not supported.",
			}
		}
		if partType != "text" {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "unsupported_feature",
				message: "Only text content parts are supported.",
			}
		}
		rawText, ok := part["text"]
		if !ok || httpIsNull(rawText) {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Content part text is required.",
			}
		}
		var text string
		if err := json.Unmarshal(rawText, &text); err != nil {
			return &httpFail{
				status:  http.StatusBadRequest,
				code:    "invalid_messages",
				message: "Content part text must be a string.",
			}
		}
	}
	return nil
}
