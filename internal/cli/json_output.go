package cli

import (
	"encoding/json"
	"fmt"
	"os"
)

// jsonOutput writes a JSON response and returns nil on success
func (a *App) jsonOutput(ok bool, data interface{}) error {
	result := map[string]interface{}{
		"ok": ok,
	}

	if ok {
		result["data"] = data
	} else {
		if err, isErr := data.(error); isErr {
			result["error"] = map[string]string{
				"code":    "unknown",
				"message": err.Error(),
			}
		} else {
			result["error"] = data
		}
	}

	output, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encoding JSON: %w", err)
	}

	fmt.Println(string(output))
	return nil
}

// jsonOutputMap writes a JSON response from a map
func (a *App) jsonOutputMap(data interface{}) error {
	return a.jsonOutput(true, data)
}

// jsonError writes a JSON error response
func jsonError(code string, message string) error {
	result := map[string]interface{}{
		"ok": false,
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	}

	output, _ := json.Marshal(result)
	fmt.Fprintln(os.Stderr, string(output))
	return &emittedJSONError{msg: code + ": " + message}
}

// emittedJSONError marks an error whose JSON envelope was already written, so
// PrintError does not print a second one.
type emittedJSONError struct{ msg string }

func (e *emittedJSONError) Error() string { return e.msg }

// jsonErrorCodes names each exit-code category in the JSON envelope.
var jsonErrorCodes = map[int]string{
	ExitError:    "error",
	ExitUsage:    "usage",
	ExitNotFound: "not_found",
	ExitConflict: "conflict",
	ExitNetwork:  "network",
	ExitRefused:  "refused",
}

// jsonErrorEnvelope is {"ok":false,"error":{"code","message"}} for err.
func jsonErrorEnvelope(err error) []byte {
	code, ok := jsonErrorCodes[ExitCodeFor(err)]
	if !ok {
		code = "error"
	}
	out, _ := json.Marshal(map[string]interface{}{
		"ok":    false,
		"error": map[string]string{"code": code, "message": err.Error()},
	})
	return out
}
