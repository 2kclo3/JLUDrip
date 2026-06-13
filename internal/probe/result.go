package probe

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

type AttemptResult struct {
	Attempted    bool   `json:"attempted"`
	Success      bool   `json:"success"`
	DurationMS   int64  `json:"duration_ms"`
	ResponseType string `json:"response_type,omitempty"`
	ResponseLen  int    `json:"response_len,omitempty"`
	ErrorClass   string `json:"error_class,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type Observation struct {
	Code string `json:"code"`
}

type Result struct {
	StartedAt        time.Time `json:"started_at"`
	FinishedAt       time.Time `json:"finished_at"`
	StageRequested   string    `json:"stage_requested"`
	ServerConfigured string    `json:"server"`
	ServerResolved   string    `json:"server_resolved"`
	Port             int       `json:"port"`
	Interface        string    `json:"interface"`
	BindIPRedacted   string    `json:"bind_ip"`
	MACRedacted      string    `json:"mac"`

	Challenge   AttemptResult `json:"challenge"`
	Login       AttemptResult `json:"login"`
	Keep38      AttemptResult `json:"keep38"`
	Keep40Extra AttemptResult `json:"keep40_extra"`
	Keep40Type1 AttemptResult `json:"keep40_type1"`
	Keep40Type3 AttemptResult `json:"keep40_type3"`
	Logout      AttemptResult `json:"logout"`

	ProfileName       string `json:"profile"`
	ProfileUnverified bool   `json:"profile_unverified"`
	RequestCount      int    `json:"request_count"`
	TimedOut          bool   `json:"timed_out"`
	FinalState        string `json:"final_state"`
	FinalErrorClass   string `json:"final_error_class,omitempty"`
	FinalErrorMessage string `json:"final_error_message,omitempty"`

	Observations []Observation `json:"observations,omitempty"`
}

func (r Result) WriteJSON(w io.Writer) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(r)
}

func (r Result) WriteHuman(w io.Writer) error {
	if _, err := fmt.Fprintf(w, "probe stage=%s state=%s profile=%s (unverified)\n", r.StageRequested, r.FinalState, r.ProfileName); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "server=%s port=%d interface=%s bind_ip=%s mac=%s requests=%d\n",
		r.ServerConfigured, r.Port, r.Interface, r.BindIPRedacted, r.MACRedacted, r.RequestCount); err != nil {
		return err
	}
	for _, attempt := range []struct {
		name   string
		result AttemptResult
	}{
		{"challenge", r.Challenge},
		{"login", r.Login},
		{"keep38", r.Keep38},
		{"keep40_extra", r.Keep40Extra},
		{"keep40_type1", r.Keep40Type1},
		{"keep40_type3", r.Keep40Type3},
		{"logout", r.Logout},
	} {
		if !attempt.result.Attempted {
			continue
		}
		if _, err := fmt.Fprintf(w, "%s success=%t duration_ms=%d response_type=%s response_len=%d error_class=%s\n",
			attempt.name,
			attempt.result.Success,
			attempt.result.DurationMS,
			attempt.result.ResponseType,
			attempt.result.ResponseLen,
			attempt.result.ErrorClass,
		); err != nil {
			return err
		}
	}
	if r.FinalErrorClass != "" {
		_, err := fmt.Fprintf(w, "final_error class=%s message=%s\n", r.FinalErrorClass, r.FinalErrorMessage)
		return err
	}
	return nil
}
