package mobile

import (
	"strconv"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func failureTitle(r *inbox.TurnResult) string {
	if r.Code == "outcome_unknown" {
		return i18n.T("chat_turn_uncertain")
	}
	if r.Kind != "model_request" && r.Kind != "model_recovery" {
		return i18n.T("chat_turn_failed_title")
	}
	if r.ContextOverflow {
		return i18n.T("chat_turn_too_long")
	}
	switch r.Reason {
	case "unauthorized":
		return i18n.T("chat_turn_auth_failed")
	case "rate_limited":
		return i18n.T("chat_turn_rate_limited")
	case "quota", "quota_exceeded", "usage_limit_reached", "shared_usage_limit":
		return i18n.T("chat_turn_quota")
	case "timeout", "wait_exhausted":
		return i18n.T("chat_turn_timeout")
	case "invalid_response":
		return i18n.T("chat_turn_invalid_response")
	case "context_window_exceeded":
		return i18n.T("chat_turn_too_long")
	case "shared_usage_unavailable", "server_overloaded", "local_failure":
		return i18n.T("chat_turn_unavailable")
	case "invalid_request", "invalid_prompt", "policy_violation":
		return i18n.T("chat_turn_rejected")
	case "response_incomplete":
		return i18n.T("chat_turn_incomplete")
	}
	if r.Kind == "model_recovery" {
		return i18n.T("chat_turn_recovery_failed")
	}
	return i18n.T("chat_turn_model_failed")
}

func retryTitle(retry *inbox.Retry) string {
	attempt := strconv.FormatInt(retry.Attempt, 10)
	if retry.Limit > 0 {
		attempt += "/" + strconv.FormatInt(retry.Limit, 10)
	}
	title := i18n.With("chat_turn_retry", "attempt", attempt)
	if retry.Fallback {
		title = i18n.T("chat_turn_fallback")
	}
	return title
}

func resultStatus(status string, r *inbox.TurnResult) string {
	if r.ElapsedMS > 0 && r.ElapsedMS < int64((1<<63-1)/time.Millisecond) {
		elapsed := time.Duration(r.ElapsedMS) * time.Millisecond
		if elapsed >= time.Second {
			elapsed = elapsed.Round(time.Second)
		}
		status += " " + elapsed.String()
	}
	return status
}

func resultText(title string, m inbox.Message) string {
	r := m.Result
	parts := []string{title}
	if r.Code != "" {
		parts = append(parts, r.Code)
	}
	if m.Text != "" {
		parts = append(parts, m.Text)
	}
	return strings.Join(parts, "\n")
}
