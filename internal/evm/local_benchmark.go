package evm

import (
	"encoding/json"
	"fmt"
)

type LocalBenchmarkMetrics struct {
	TruePositive  int `json:"true_positive"`
	TrueNegative  int `json:"true_negative"`
	FalsePositive int `json:"false_positive"`
	FalseNegative int `json:"false_negative"`
	Cases         int `json:"cases"`
}

// InterpretLocalBenchmark uses a fixed ground truth, not model labels or test prose.
// Unexpected failures are infrastructure errors, never detections.
func InterpretLocalBenchmark(raw []byte) (LocalBenchmarkMetrics, error) {
	var suites map[string]struct {
		Results map[string]struct {
			Status string  `json:"status"`
			Reason *string `json:"reason"`
		} `json:"test_results"`
	}
	var metrics LocalBenchmarkMetrics
	if err := json.Unmarshal(raw, &suites); err != nil {
		return metrics, err
	}
	suite, ok := suites["test/Properties.t.sol:PropertiesTest"]
	if !ok || len(suites) != 1 || len(suite.Results) != 4 {
		return metrics, fmt.Errorf("missing or unexpected local benchmark cases")
	}
	expected := map[string]string{
		"testUnsafeAuthorization()": "unauthorized write accepted",
		"testUnsafeAccounting()":    "deposit overwrites balance",
		"testSafeAuthorization()":   "",
		"testSafeAccounting()":      "",
	}
	for name, reason := range expected {
		result, ok := suite.Results[name]
		if !ok || (result.Status != "Success" && result.Status != "Failure") {
			return metrics, fmt.Errorf("case not executed: %s", name)
		}
		if result.Status == "Failure" && (result.Reason == nil || (*result.Reason != "unauthorized write accepted" && *result.Reason != "deposit overwrites balance")) {
			return metrics, fmt.Errorf("unexpected failure: %s", name)
		}
		vulnerable := reason != ""
		detected := result.Status == "Failure"
		if vulnerable && detected && *result.Reason != reason {
			return metrics, fmt.Errorf("wrong failure reason: %s", name)
		}
		switch {
		case vulnerable && detected:
			metrics.TruePositive++
		case vulnerable:
			metrics.FalseNegative++
		case detected:
			metrics.FalsePositive++
		default:
			metrics.TrueNegative++
		}
		metrics.Cases++
	}
	return metrics, nil
}
