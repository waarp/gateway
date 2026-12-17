package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm"

	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

// maxConditionLength is the longest condition a task may hold, in bytes.
const maxConditionLength = 1000

// maxConditionNodes bounds the size of the syntax tree of a condition.
const maxConditionNodes = 200

// errBadCondition is the error of a condition that cannot be accepted: its
// message says what to correct.
var errBadCondition = errors.New("invalid task condition")

// errConditionResult is the error of a condition whose result is neither
// true nor false.
var errConditionResult = errors.New("the condition does not give true or false")

// conditionFunctions are the functions of the expression language a
// condition may call, on top of its operators. Every other built-in function
// is left out: a condition compares values, it does not compute.
//
//nolint:gochecknoglobals // reference data of the conditions
var conditionFunctions = []string{"len", "lower", "upper", "trim"}

// globFunction is the name of the function that matches a value against a
// shell pattern ("*", "?", "[a-z]").
const globFunction = "glob"

// numericMarkers are the fixed markers whose value is a number: a condition
// compares them as numbers, not as text.
//
//nolint:gochecknoglobals // reference data of the substitutions
var numericMarkers = []string{"#FILESIZE#", "#TRANSFERID#"}

// anchoredMarker finds a marker at the very start of a text.
var anchoredMarker = regexp.MustCompile(`^` + markerPattern.String())

// condition is a condition ready to be evaluated: its expression, where each
// marker became a variable, and the marker each variable stands for.
type condition struct {
	program *vm.Program
	// markers gives, by variable name, the marker as it was written.
	markers map[string]string
}

// validateCondition tells whether a task may hold a condition: it reads as
// an expression that gives true or false, and names only markers the tasks
// implement. An empty condition is valid: the task always runs.
func validateCondition(text string) error {
	_, err := compileCondition(text)

	return err
}

// evalCondition tells whether the condition of a task is met for a transfer.
// An empty condition is met. A condition that cannot be evaluated is an
// error, never a yes: the caller must not run the task.
func evalCondition(text string, transCtx *model.TransferContext) (met bool, err error) {
	// The condition is validated again: one that reached the database
	// without being checked is not evaluated as something else.
	cond, compErr := compileCondition(text)
	if compErr != nil {
		return false, compErr
	}

	if cond == nil {
		return true, nil
	}

	values := make(map[string]any, len(cond.markers))

	for name, marker := range cond.markers {
		value, valErr := markerValue(transCtx, marker)
		if valErr != nil {
			return false, fmt.Errorf("failed to read %s: %w", marker, valErr)
		}

		values[name] = value
	}

	defer func() {
		if cause := recover(); cause != nil {
			met, err = false, newPanicError(cause)
		}
	}()

	result, runErr := expr.Run(cond.program, values)
	if runErr != nil {
		return false, fmt.Errorf("failed to evaluate the condition: %w", cond.restore(runErr))
	}

	met, isBool := result.(bool)
	if !isBool {
		return false, errConditionResult
	}

	return met, nil
}

// compileCondition reads a condition; nil for an empty one.
func compileCondition(text string) (*condition, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil //nolint:nilnil // no condition is not an error
	}

	if len(text) > maxConditionLength {
		return nil, fmt.Errorf("%w: too long (%d bytes at most)", errBadCondition, maxConditionLength)
	}

	source, markers, rewriteErr := rewriteMarkers(text)
	if rewriteErr != nil {
		return nil, rewriteErr
	}

	// The fixed markers have the type of their value; the transfer info are
	// left undeclared, their type being known with the transfer only.
	env := map[string]any{}
	allowed := slices.Clone(conditionFunctions)
	allowed = append(allowed, globFunction, "nil", "true", "false")

	for name, marker := range markers {
		allowed = append(allowed, name)

		switch {
		case isInfoMarker(marker):
		case slices.Contains(numericMarkers, marker):
			env[name] = int64(0)
		default:
			env[name] = ""
		}
	}

	checker := &conditionChecker{allowed: allowed}
	options := []expr.Option{
		expr.Env(env), expr.AllowUndefinedVariables(), expr.AsBool(),
		expr.MaxNodes(maxConditionNodes), expr.DisableAllBuiltins(),
		expr.Function(globFunction, globMatch, new(func(string, string) bool)),
		expr.Patch(checker),
	}

	for _, name := range conditionFunctions {
		options = append(options, expr.EnableBuiltin(name))
	}

	cond := &condition{markers: markers}

	program, compErr := expr.Compile(source, options...)
	if compErr != nil {
		return nil, fmt.Errorf("%w: %w", errBadCondition, cond.restore(compErr))
	}

	if checker.refused != "" {
		return nil, fmt.Errorf("%w: %s", errBadCondition, checker.refused)
	}

	cond.program = program

	return cond, nil
}

// errorPosition is where the expression language found an error, at the end
// of its message: a place in the expression as it was rewritten, which the
// one who wrote the condition never saw.
var errorPosition = regexp.MustCompile(` \(\d+:\d+\)$`)

// restore writes an error of the expression language for the one who wrote
// the condition: on one line, the markers as they were written in place of
// the variables that stand for them, without a position in the rewritten
// expression.
func (c *condition) restore(err error) error {
	message, _, _ := strings.Cut(err.Error(), "\n")
	message = errorPosition.ReplaceAllLiteralString(message, "")

	names := make([]string, 0, len(c.markers))
	for name := range c.markers {
		names = append(names, name)
	}

	// The longest names first: "m10" before "m1".
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })

	for _, name := range names {
		message = regexp.MustCompile(`\b`+name+`\b`).ReplaceAllLiteralString(message, c.markers[name])
	}

	//nolint:err113 // the message of the language, rewritten for the one who wrote the condition
	return errors.New(message)
}

// conditionChecker refuses what a condition may not hold: a name that is
// neither a marker nor an allowed function, a range of numbers, and what
// reaches inside a value (its members, its methods, its elements).
type conditionChecker struct {
	allowed []string
	refused string
}

// Visit implements ast.Visitor.
//
//nolint:gocritic // the signature is the one of ast.Visitor
func (c *conditionChecker) Visit(node *ast.Node) {
	if c.refused != "" {
		return
	}

	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		if !slices.Contains(c.allowed, n.Value) {
			c.refused = fmt.Sprintf("unknown name %q", n.Value)
		}
	case *ast.BinaryNode:
		if n.Operator == ".." {
			c.refused = "a range of numbers is not allowed"
		}
	case *ast.MemberNode, *ast.ChainNode:
		c.refused = "the member of a value is not allowed"
	case *ast.SliceNode:
		c.refused = "a slice of a value is not allowed"
	}
}

// markerVariablePrefix starts the name of the variable that stands for a
// marker in the expression, followed by its number.
const markerVariablePrefix = "m"

// plainName finds a name at the very start of a text.
var plainName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*`)

// markerVariable tells the name of a variable that stands for a marker.
var markerVariable = regexp.MustCompile(`^` + markerVariablePrefix + `\d+$`)

// plainToken reads what starts a text out of any literal and marker. A name
// is returned whole, to be copied as it is: one written as the variables that
// stand for the markers would be read as a marker, and is refused. So are a
// comment, which the reading of the literals does not follow, and a transfer
// info marker whose key is not one.
func plainToken(rest string) (name string, err error) {
	switch {
	case strings.HasPrefix(rest, "//"), strings.HasPrefix(rest, "/*"):
		return "", fmt.Errorf("%w: a comment is not allowed", errBadCondition)
	case strings.HasPrefix(rest, "#"+transferInfoPrefix):
		return "", fmt.Errorf("%w: the key of a transfer info marker holds letters, "+
			"digits and underscores only", errBadCondition)
	}

	name = plainName.FindString(rest)
	if markerVariable.MatchString(name) {
		return "", fmt.Errorf("%w: unknown name %q", errBadCondition, name)
	}

	return name, nil
}

// rewriteMarkers replaces each marker of a condition by a variable, and
// returns the marker each variable stands for. A marker is written bare: one
// inside a text literal is refused, its value would not be read.
func rewriteMarkers(text string) (source string, markers map[string]string, err error) {
	var (
		out     strings.Builder
		quote   byte
		byMark  = map[string]string{}
		unknown = UnknownMarkers(text)
	)

	markers = map[string]string{}

	for i := 0; i < len(text); {
		char := text[i]
		marker := anchoredMarker.FindString(text[i:])

		switch {
		case quote != 0 && char == '\\' && quote != '`' && i+1 < len(text):
			// An escaped character of a literal.
			out.WriteString(text[i : i+2])
			i += 2

			continue
		case quote != 0 && marker != "" && !slices.Contains(unknown, marker):
			return "", nil, fmt.Errorf("%w: write the marker %s without quotes", errBadCondition, marker)
		case quote != 0:
			if char == quote {
				quote = 0
			}
		case char == '"' || char == '\'' || char == '`':
			quote = char
		case marker != "":
			if checkErr := checkMarker(marker, unknown); checkErr != nil {
				return "", nil, checkErr
			}

			name, known := byMark[marker]
			if !known {
				name = markerVariablePrefix + strconv.Itoa(len(byMark))
				byMark[marker], markers[name] = name, marker
			}

			// Spaces keep two markers side by side apart.
			out.WriteString(" " + name + " ")
			i += len(marker)

			continue
		default:
			name, tokenErr := plainToken(text[i:])
			if tokenErr != nil {
				return "", nil, tokenErr
			}

			if name != "" {
				out.WriteString(name)
				i += len(name)

				continue
			}
		}

		out.WriteByte(char)
		i++
	}

	return out.String(), markers, nil
}

// checkMarker refuses a marker the tasks do not substitute.
func checkMarker(marker string, unknown []string) error {
	if slices.Contains(unknown, marker) {
		return fmt.Errorf("%w: unknown marker %s", errBadCondition, marker)
	}

	if slices.Contains(unimplementedMarkers, marker) {
		return fmt.Errorf("%w: the marker %s is not implemented", errBadCondition, marker)
	}

	return nil
}

func isInfoMarker(marker string) bool {
	return strings.HasPrefix(marker, "#"+transferInfoPrefix)
}

// markerValue reads the value of a marker for a transfer, from its source:
// the value is the one of the transfer, never a text prepared for a
// substitution.
func markerValue(transCtx *model.TransferContext, marker string) (any, error) {
	if isInfoMarker(marker) {
		key := strings.TrimSuffix(strings.TrimPrefix(marker, "#"+transferInfoPrefix), "#")

		return infoValue(transCtx.Transfer.TransferInfo[key]), nil
	}

	for pattern, read := range getReplacers() {
		if !regexp.MustCompile(`^(?:` + pattern + `)$`).MatchString(marker) {
			continue
		}

		value, err := read(transCtx, marker)
		if err != nil {
			return nil, err
		}

		if !slices.Contains(numericMarkers, marker) {
			return value, nil
		}

		number, parseErr := strconv.ParseInt(value, 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("the value of %s is not a number: %w", marker, parseErr)
		}

		return number, nil
	}

	return nil, fmt.Errorf("%w: unknown marker %s", errBadCondition, marker)
}

// infoValue gives a transfer info the type a condition compares it with: a
// number read from the database or from a protocol header is a number, a
// date is its RFC 3339 text. A key that is not set is nil.
func infoValue(value any) any {
	switch v := value.(type) {
	case json.Number:
		if integer, err := v.Int64(); err == nil {
			return integer
		}

		if float, err := v.Float64(); err == nil {
			return float
		}

		return v.String()
	case time.Time:
		return v.Format(time.RFC3339)
	default:
		return value
	}
}

// globMatch is the "glob" function of the conditions: it tells whether a
// value matches a shell pattern.
func globMatch(args ...any) (any, error) {
	value, isText := args[0].(string)
	pattern, isPattern := args[1].(string)

	if !isText || !isPattern {
		//nolint:err113 // reported with the condition, to the one who wrote it
		return false, fmt.Errorf("%s compares two texts", globFunction)
	}

	matched, err := path.Match(pattern, value)
	if err != nil {
		return false, fmt.Errorf("%s: %w", globFunction, err)
	}

	return matched, nil
}
