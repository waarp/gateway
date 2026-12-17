package tasks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

// conditionContext is a transfer the conditions of the tests are evaluated
// on: a received file, with transfer info of several kinds.
func conditionContext(file string, info map[string]any) *model.TransferContext {
	return &model.TransferContext{
		Rule: &model.Rule{Name: "incoming"},
		Transfer: &model.Transfer{
			ID:           42,
			LocalPath:    "/data/in/" + file,
			Filesize:     999,
			TransferInfo: info,
		},
	}
}

func TestConditionIsEvaluatedOnTheTransfer(t *testing.T) {
	t.Parallel()

	ctx := conditionContext("report.csv", map[string]any{
		"encoding": "EBCDIC",
		"lot":      json.Number("5"),
		"ratio":    json.Number("0.5"),
		"urgent":   true,
	})

	for _, test := range []struct {
		name, condition string
		want            bool
	}{
		{"equal text", `#TRUEFILENAME# == "report.csv"`, true},
		{"unequal text", `#TRUEFILENAME# == "report.txt"`, false},
		{"the rule", `#RULE# != "outgoing"`, true},
		{"glob", `glob(#TRUEFILENAME#, "*.csv")`, true},
		{"glob, no match", `glob(#TRUEFILENAME#, "*.txt")`, false},
		{"regular expression", `#TRUEFILENAME# matches "^rep.*\\.csv$"`, true},
		{"contains", `#TRUEFILENAME# contains "port"`, true},
		{"starts and ends", `#TRUEFILENAME# startsWith "rep" and #TRUEFILENAME# endsWith ".csv"`, true},
		{"one of a list", `#FILEEXTENSION# in [".csv", ".txt"]`, true},
		{"and, or, not", `not (#RULE# == "x") and (#TRUEFILENAME# == "a" or #FILESIZE# > 0)`, true},
		{"the size is a number", `#FILESIZE# > 1000`, false},
		{"the size against a decimal", `#FILESIZE# > 998.5`, true},
		{"the identifier is a number", `#TRANSFERID# == 42`, true},
		{"text info", `#TI_encoding# != "UTF-8"`, true},
		{"numeric info, read back from the database", `#TI_lot# == 5 and #TI_lot# > 3`, true},
		{"decimal info", `#TI_ratio# < 1`, true},
		{"boolean info", `#TI_urgent#`, true},
		{"info that is set", `#TI_encoding# != nil`, true},
		{"info that is not set", `#TI_absent# == nil`, true},
		{"a marker with a format", `#TIMESTAMP(YYYY)# >= "2026"`, true},
		{"allowed functions", `len(#TRUEFILENAME#) == 10 and lower(upper(#RULE#)) == trim(" incoming ")`, true},
		{"spaces around", "  #RULE# == \"incoming\"\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := evalCondition(test.condition, ctx)
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

// A value received from a partner is never read as a part of the expression.
func TestConditionTakesTheValueOfAMarkerAsData(t *testing.T) {
	t.Parallel()

	for _, hostile := range []string{`a" or "1"=="1`, `x" == "x`, `a&b<c>.csv`, `#RULE#`, `é"'` + "`.csv"} {
		ctx := conditionContext(hostile, map[string]any{"name": hostile})

		got, err := evalCondition(`#TRUEFILENAME# == "report.csv"`, ctx)
		require.NoError(t, err)
		assert.False(t, got, hostile)

		got, err = evalCondition(`#TI_name# == #TRUEFILENAME#`, ctx)
		require.NoError(t, err)
		assert.True(t, got, "the value is the one received, unescaped: %s", hostile)
	}

	// A Windows path keeps its separators.
	ctx := conditionContext("f.csv", nil)
	ctx.Transfer.LocalPath = `C:\data\in\f.csv`

	got, err := evalCondition(`#TRUEFULLPATH# == "C:\\data\\in\\f.csv"`, ctx)
	require.NoError(t, err)
	assert.True(t, got)
}

func TestConditionIsRefusedWhenItIsWritten(t *testing.T) {
	t.Parallel()

	assert.NoError(t, validateCondition(""))
	assert.NoError(t, validateCondition("   "), "no condition")
	assert.NoError(t, validateCondition(`#TI_lot# > 3 and glob(#TRUEFILENAME#, "*.csv")`))
	assert.NoError(t, validateCondition(`glob(#TRUEFILENAME#, "#lot#*.csv")`),
		"what is no known marker is plain text in a literal")

	for _, test := range []struct{ name, condition, message string }{
		{"syntax", `#TRUEFILENAME# ==`, "unexpected token"},
		{"not a yes or a no", `#TRUEFILENAME#`, "expected bool"},
		{"unknown marker", `#NOSUCHMARKER# == "a"`, "#NOSUCHMARKER#"},
		{"marker that is not implemented", `#ARCHPATH# == "a"`, "#ARCHPATH#"},
		{"marker in a literal", `"#TRUEFILENAME#" == "a.csv"`, "without quotes"},
		{"marker in a literal, single quotes", `'#RULE#' == 'a'`, "without quotes"},
		{"info key out of the marker alphabet", `#TI_my-key# == "a"`, "transfer info"},
		{"two markers side by side", `#RULE##TRUEFILENAME# == "a"`, "unexpected token"},
		{"text against a number", `#FILESIZE# > "1000"`, "mismatched types"},
		{"unknown name", `filename == "a"`, "filename"},
		{"unknown function", `foo(#RULE#)`, "foo"},
		{"function left out", `repeat(#RULE#, 3) == "a"`, "repeat"},
		{"iteration", `all(1..3, # > 0)`, "all"},
		{"range", `len(1..999999999) > 0`, "range"},
		{"the environment", `$env["m0"] == "a"`, "$env"},
		{"regular expression that cannot be read", `#RULE# matches "("`, "regexp"},
		{"comment", `/* " */ "#RULE#" == "incoming"`, "comment"},
		{"comment to the end of the line", "// the rule\n#RULE# == \"x\"", "comment"},
		{"name of a variable that stands for a marker", `#RULE# == "incoming" or m0 == "x"`, "m0"},
		{"member of a value", `#TI_lot#.Name == "a"`, "member"},
		{"method of a value", `#TI_lot#.Add(1) == nil`, "member"},
		{"index of a value", `#TI_lot#[0] == "a"`, "member"},
		{"slice of a value", `#RULE#[0:2] == "in"`, "slice"},
		{"optional member of a value", `#TI_lot#?.Name == "a"`, "member"},
		{"too long", `#RULE# == "` + strings.Repeat("a", maxConditionLength) + `"`, "too long"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			err := validateCondition(test.condition)
			require.Error(t, err)
			assert.ErrorIs(t, err, errBadCondition)
			assert.Contains(t, err.Error(), test.message)
		})
	}
}

// What cannot be known when the condition is written fails when it is
// evaluated: the task never runs by default.
func TestConditionFailsWhenItCannotBeEvaluated(t *testing.T) {
	t.Parallel()

	ctx := conditionContext("report.csv", map[string]any{"size": "abc", "lot": json.Number("5")})

	for _, test := range []struct{ name, condition string }{
		{"text where a number is expected", `#TI_size# > 100`},
		{"info that is not set, compared", `#TI_absent# > 100`},
		{"number given to a text function", `glob(#TI_lot#, "*")`},
		{"pattern that cannot be read", `glob(#TRUEFILENAME#, "[")`},
		{"info that is no yes or no", `#TI_size#`},
		{"condition that was never validated", `"#RULE#" == "incoming"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := evalCondition(test.condition, ctx)
			require.Error(t, err)
			assert.False(t, got)
		})
	}
}

func TestEmptyConditionIsMet(t *testing.T) {
	t.Parallel()

	got, err := evalCondition("", conditionContext("a", nil))
	require.NoError(t, err)
	assert.True(t, got)
}
