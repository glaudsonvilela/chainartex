package discoverybench

type Outcome struct {
	Vulnerable bool   `json:"known_vulnerable"`
	Decision   string `json:"decision"`
	Score      Score  `json:"score"`
}
type Metrics struct {
	Cases                         int      `json:"cases"`
	TP                            int      `json:"true_positive"`
	TN                            int      `json:"true_negative"`
	FP                            int      `json:"false_positive"`
	FN                            int      `json:"false_negative"`
	Abstentions                   int      `json:"abstentions"`
	Unevaluated                   int      `json:"unevaluated"`
	Claims                        int      `json:"claims"`
	KnownPositiveAttempts         int      `json:"known_positive_attempts"`
	VerifiedClaimPrecision        *float64 `json:"verified_claim_precision"`
	RecallOverAllPositiveAttempts *float64 `json:"recall_over_all_positive_attempts"`
	ScoredCaseFraction            float64  `json:"scored_case_fraction"`
}

func Summarize(outcomes []Outcome) Metrics {
	m := Metrics{Cases: len(outcomes)}
	for _, o := range outcomes {
		if o.Vulnerable {
			m.KnownPositiveAttempts++
		}
		if o.Decision == "finding" {
			m.Claims++
		}
		switch o.Score.Class {
		case "TP":
			m.TP++
		case "TN":
			m.TN++
		case "FP":
			m.FP++
		case "FN":
			m.FN++
		case "abstention":
			m.Abstentions++
		default:
			m.Unevaluated++
		}
	}
	if m.Claims > 0 {
		value := float64(m.TP) / float64(m.Claims)
		m.VerifiedClaimPrecision = &value
	}
	if m.KnownPositiveAttempts > 0 {
		value := float64(m.TP) / float64(m.KnownPositiveAttempts)
		m.RecallOverAllPositiveAttempts = &value
	}
	if m.Cases > 0 {
		m.ScoredCaseFraction = float64(m.TP+m.TN+m.FP+m.FN) / float64(m.Cases)
	}
	return m
}
