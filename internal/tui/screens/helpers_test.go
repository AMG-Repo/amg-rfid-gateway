package screens

import "strings"

// contains reports whether substr is within s (shared by the screen tests).
func contains(s, substr string) bool { return strings.Contains(s, substr) }
