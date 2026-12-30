package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// A Custom Code check scores an output with the Evaluation's own script.
// It is JavaScript run inside Core like a Code node's: no network, files
// or secrets, ten seconds, bounded memory.

const evalCodeHint = "return true, false, a score from 0 to 1, or {score, reason}"

func evalCodeSource(code string) string {
	return "(function () {\nvar __r = (function (output, expected, input, seconds, state, error) {\n" + code +
		"\n})(__output, __expected, __input, __seconds, __state, __error);\nreturn __r === undefined ? null : JSON.stringify(__r);\n})()"
}

func checkEvalCode(code string) error {
	if len(code) > maxCodeLength {
		return fmt.Errorf("keep scripts under %d characters", maxCodeLength)
	}
	if secretsUse.MatchString(code) {
		return errors.New("secrets are never readable from scripts")
	}
	if _, err := goja.Compile("code", evalCodeSource(code), true); err != nil {
		return fmt.Errorf("the script does not compile: %s", firstLine(err.Error()))
	}
	return nil
}

// scoreCode runs a check's script on a case's result.
func scoreCode(ctx context.Context, ch EvalCheck, c EvalCase, res EvalResult) EvalCheckResult {
	out := EvalCheckResult{Kind: "code"}
	code := str(ch.Value)
	if err := checkEvalCode(code); err != nil {
		out.Detail = err.Error()
		return out
	}
	raw, err := runScript(context.WithoutCancel(ctx), evalCodeSource(code), map[string]any{
		"__output": normJSON(res.Output), "__expected": normJSON(c.Expected), "__input": normJSON(c.Input),
		"__seconds": float64(res.DurationMs) / 1000, "__state": res.State, "__error": res.Error,
	}, "", defaultCodeTimeout*time.Second, nil, func(string) {})
	if err != nil {
		out.Detail = "the script failed: " + err.Error()
		return out
	}
	var v any
	_ = json.Unmarshal([]byte(raw), &v)
	reason := ""
	if m, ok := v.(map[string]any); ok {
		reason = strings.TrimSpace(textOr(m["reason"]))
		v = m["score"]
	}
	switch s := v.(type) {
	case bool:
		out.Detail = "failed"
		if s {
			out.Score, out.Detail = 1, "passed"
		}
	case float64:
		out.Score = math.Max(0, math.Min(1, s))
		out.Detail = fmt.Sprintf("scored %.2f", out.Score)
	default:
		out.Detail = "the script gave no score: " + evalCodeHint
		return out
	}
	if reason != "" {
		out.Detail = clipResult(reason, 500)
	}
	return out
}

// textOr is a value as text, empty for none.
func textOr(v any) string {
	if v == nil {
		return ""
	}
	return textOf(v)
}
