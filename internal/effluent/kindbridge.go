package effluent

import "sync"

// FormatSlogDelivery formats one delivery for a slog target.
func FormatSlogDelivery(delivery Delivery, format string) (string, error) {
	return formatSlogDelivery(delivery, format)
}

// WriteSlogRecord writes one formatted slog record.
func WriteSlogRecord(files map[string]*sync.Mutex, output, format string, limit int, record string) error {
	return (&slogAdapter{files: files}).writeRecord(slogTargetConfig{Output: output, Format: format, Limit: &limit}, record)
}

// PruneSlogFile trims a slog file to limit bytes.
func PruneSlogFile(path string, limit int) error {
	return pruneSlogFile(path, limit)
}
