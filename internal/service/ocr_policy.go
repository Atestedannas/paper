package service

import (
	"os"
	"strconv"
	"strings"
)

// PythonVisualServiceURL gates all optional OCR/rendered visual service calls.
func PythonVisualServiceURL() string {
	if !ocrEnhancementEnabled() {
		return ""
	}
	if raw, set := os.LookupEnv("PDF_VALIDATION_ENABLED"); set {
		enabled, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil || !enabled {
			return ""
		}
	}
	return strings.TrimSpace(os.Getenv("PYTHON_SERVICE_URL"))
}

// ocrEnhancementEnabled is the master switch for optional OCR/visual calls.
func ocrEnhancementEnabled() bool {
	raw, set := os.LookupEnv("OCR_ENABLED")
	if !set {
		return false
	}
	enabled, err := strconv.ParseBool(strings.TrimSpace(raw))
	return err == nil && enabled
}
