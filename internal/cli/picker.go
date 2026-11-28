package cli

// PickerResult represents the result of an interactive account selection.
type PickerResult struct {
	Index int    // -1 if cancelled
	Key   string // account key, empty if cancelled
}
