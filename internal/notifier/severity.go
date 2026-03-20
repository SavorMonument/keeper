package notifier

import (
	"fmt"
	"strings"
)

type Severity int

const (
	Low Severity = iota
	Medium
	High
)

func (p Severity) String() string {
	switch p {
	case Low:
		return "Low"
	case Medium:
		return "Medium"
	case High:
		return "High"
	default:
		return "Unknown"
	}
}

func SeverityFromString(severityStr string) (Severity, error) {
	severityStr = strings.ToLower(severityStr)
	switch severityStr {
	case "low":
		return Low, nil
	case "medium":
		return Medium, nil
	case "high":
		return High, nil
	default:
		return Low, fmt.Errorf("invalid severity: %s", severityStr)
	}
}
