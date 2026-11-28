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
	return fmt.Errorf("%s: %s", code, message)
}
