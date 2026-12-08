package responseevent

import "testing"

func TestClassifyLimit(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    LimitKind
	}{
		{name: "typed quota", payload: `{"type":"error","error":{"code":"copilot_quota_exhausted"}}`, want: LimitQuota},
		{name: "failed rate limit", payload: `{"type":"response.failed","response":{"error":{"type":"rate_limit_exceeded"}}}`, want: LimitTemporary},
		{name: "raw Copilot error", payload: `{"error":{"message":"Copilot quota exhausted"}}`, want: LimitQuota},
		{name: "raw string error", payload: `{"error":"too many requests"}`, want: LimitTemporary},
		{name: "non-limit error", payload: `{"type":"error","error":{"code":"invalid_request_error"}}`, want: LimitNone},
		{name: "server overload", payload: `{"type":"error","error":{"code":"server_is_overloaded","type":"service_unavailable_error","message":"Illustrative upstream overload"}}`, want: LimitOverloaded},
		{name: "nested capacity error", payload: `{"type":"response.failed","response":{"error":{"code":"model_capacity_exceeded"}}}`, want: LimitOverloaded},
		{name: "raw overload", payload: `{"error":{"code":"server_overloaded"}}`, want: LimitOverloaded},
		{name: "overload with rate limit type", payload: `{"error":{"type":"rate_limit_error","code":"server_is_overloaded"}}`, want: LimitOverloaded},
		{name: "quota takes precedence", payload: `{"error":{"type":"server_overloaded","code":"insufficient_quota"}}`, want: LimitQuota},
		{name: "capacity message", payload: `{"error":{"message":"Selected model is at capacity. Please try a different model."}}`, want: LimitOverloaded},
		{name: "overload message", payload: `{"type":"error","error":{"message":"Our servers are currently overloaded. Please try again later."}}`, want: LimitOverloaded},
		{name: "ordinary output mentioning overload", payload: `{"type":"response.output_text.delta","delta":"Our servers are currently overloaded.","code":"server_is_overloaded"}`, want: LimitNone},
		{name: "non-error event", payload: `{"type":"response.output_text.delta","code":"quota_exhausted","message":"quota exhausted"}`, want: LimitNone},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ClassifyLimit([]byte(test.payload)); got != test.want {
				t.Fatalf("ClassifyLimit(%s) = %d, want %d", test.payload, got, test.want)
			}
		})
	}
}
