package rules

import (
	"iter"
	"slices"
	"strings"

	"code.waarp.fr/lib/gui"
	"golang.org/x/exp/collection/set"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/protoform"
	"code.waarp.fr/apps/gateway/gateway/pkg/tasks"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

// The forms of the tasks are built from one typed description per task type:
// its cards, each with the arguments the task reads there, how the form asks
// for each one, and whether the task requires it. The texts come
// from the catalogue (task_types.<slug>, task_types.group). The description
// takes over the definitions of the former tasks page (its fields, lists,
// labels and help texts) and a test checks it against the arguments of the
// tasks in pkg/tasks: none missing, none extra; another one, that every
// argument has one place only, in the cards.

// argKind is how the form asks for an argument of a task.
type argKind int

const (
	argText     argKind = iota // a line of text: a path, a pattern, a variable
	argBool                    // a box: "true" when ticked, nothing otherwise
	argInt                     // a whole number, between Min and Max
	argDecimal                 // a decimal number, between Min and Max
	argDuration                // a duration: 30s, 5m, 1h30m
	argOctal                   // permissions in octal: 640
	argChoice                  // one of the values of Choices
	argRef                     // the name of an object of the gateway (Ref)
	argJSON                    // a JSON object
	argICAP                    // the address of an ICAP server, "icap://" optional (the gateway adds it)
	argPairs                   // free keys and values, one "key=value" a line (SETINFO)
	argCharset                 // a character set alone (REFORMAT), in a list to type in, by groups
)

// refKind is the kind of object an argument names.
type refKind int

const (
	refNone          refKind = iota
	refKey                   // a cryptographic key
	refSMTP                  // an SMTP credential, by its address
	refTemplate              // an email template
	refPartner               // a remote partner
	refRemoteAccount         // the login of a remote account, grouped by partner
	refClient                // a local client
	refServer                // a local server
	refLocalAccount          // the login of a local account, grouped by server
	refRule                  // a transfer rule
)

// choiceValue is a value of a choice, with the catalogue key of its label ("" for
// the value itself).
type choiceValue struct {
	Value string
	Key   string
}

func choiceValues(list []string) []choiceValue {
	out := make([]choiceValue, 0, len(list))
	for _, v := range list {
		out = append(out, choiceValue{Value: v})
	}

	return out
}

// argWhen: an argument that only matters when another one has a value (the
// path of a refused file when it is moved, the time limit of a synchronous
// transfer); it is shown, read and, when Required, required only then. Value
// may hold several values, separated by spaces.
type argWhen struct {
	Arg   string
	Value string
}

// holds says whether a value is one of those of the condition.
func (w *argWhen) holds(value string) bool {
	return slices.Contains(strings.Fields(w.Value), value)
}

// argSpec is an argument of a task. Seconds: a duration the form asks in
// seconds, stored as "30s". Millis: a duration the form asks as "30s, 5m,
// 1h30m", stored as the whole number of milliseconds the product reads; empty,
// no limit. Summary: shown on the folded line of the task, with its type.
// Modes: a box asked as two buttons, the catalogue keys of the labels of ""
// and of "true". Wide: over the whole width of its card. Check: the type the
// kit checks a text against (the durations and the permissions take theirs
// from their kind). Exclusive: an argument that the product refuses when its
// condition does not hold, left out then rather than kept as stored.
type argSpec struct {
	Name      string
	Kind      argKind
	Required  bool
	Min, Max  float64 // bounds of a number, decimals for a decimal argument; Max 0: none
	Float32   bool    // a decimal the gateway stores in 32 bits
	Step      float64 // the step of the arrows of a number field; 0: 1 for a whole number, any for a decimal
	Choices   func() []choiceValue
	None      string // the catalogue key of the empty choice of an optional argument; "": "None"
	Ref       refKind
	Seconds   bool
	Millis    bool
	Summary   bool
	Modes     [2]string
	When      *argWhen
	Exclusive bool
	Wide      bool
	Check     gui.Check
}

// groupKind is what a card of the form of a task holds.
type groupKind int

const (
	groupArgs     groupKind = iota // its arguments, side by side
	groupInfos                     // the transfer information: its copy and its rows (copyInfo, info)
	groupExchange                  // TRANSFER: the direction, the rule, the partner and its account, the client
	groupEncoding                  // TRANSCODE: the direction, then the character sets of its two sides
)

// argGroup is a card of the form of a task: its title (a key under
// task_types.group, "" for none), what it holds, the arguments it asks for,
// a note under its title (a catalogue key), its columns (two, or three short
// fields), and the value of an argument that shows it (When; nil, always
// shown).
type argGroup struct {
	Title   string
	Kind    groupKind
	Args    []argSpec
	Note    string
	Columns int
	When    *argWhen
}

func group(title string, args ...argSpec) argGroup { return argGroup{Title: title, Args: args} }

// infoGroup is the card of the transfer information of a task that copies it
// or sets its object: the information, and whether to copy that of the
// transfer.
func infoGroup() argGroup {
	return argGroup{
		Title: "infos", Kind: groupInfos,
		Args: []argSpec{{Name: "info", Kind: argJSON}, boolArg("copyInfo")},
	}
}

// own are the arguments a card of information, of exchange or of encoding
// reads itself: all those of the first two, the character sets of the third
// (it asks for its other arguments as fields, as a card of arguments does).
func (g *argGroup) own() iter.Seq[string] {
	switch g.Kind {
	case groupInfos, groupExchange:
		return g.names()
	case groupEncoding:
		return utils.IterOn(encodingFrom, encodingTo)
	case groupArgs:
	}

	return utils.EmptySeq[string]()
}

// names are the names of the arguments of the card.
func (g *argGroup) names() iter.Seq[string] {
	return func(yield func(string) bool) {
		for i := range g.Args {
			if !yield(g.Args[i].Name) {
				return
			}
		}
	}
}

// asks says whether the card asks for an argument.
func (g *argGroup) asks(name string) bool {
	return slices.ContainsFunc(g.Args, func(a argSpec) bool { return a.Name == name })
}

// taskSpec is a type of task: its name in the product, its key in the
// catalogue, its cards, which hold its arguments.
type taskSpec struct {
	Type   string
	Slug   string
	Groups []argGroup
}

// taskFamily groups related task specifications under a shared display name.
type taskFamily struct {
	Name  string
	Tasks []taskSpec
}

// args are the arguments of the type, card by card, in the order of its
// cards. Nothing is copied: the arguments are read where they are.
func (s *taskSpec) args() iter.Seq[*argSpec] {
	return func(yield func(*argSpec) bool) {
		for i := range s.Groups {
			for j := range s.Groups[i].Args {
				if !yield(&s.Groups[i].Args[j]) {
					return
				}
			}
		}
	}
}

// anyArg says whether one of the arguments of the type is of the kind sought.
func (s *taskSpec) anyArg(match func(*argSpec) bool) bool {
	for arg := range s.args() {
		if match(arg) {
			return true
		}
	}

	return false
}

// pairs says whether the task sets free keys and values (SETINFO): the rows
// of its card of the transfer information are its arguments themselves.
func (s *taskSpec) pairs() bool {
	return s.anyArg(func(a *argSpec) bool { return a.Kind == argPairs })
}

// has says whether one of the cards of the type is of a kind.
func (s *taskSpec) has(kind groupKind) bool {
	for i := range s.Groups {
		if s.Groups[i].Kind == kind {
			return true
		}
	}

	return false
}

// cardOf is the card that asks for an argument.
func (s *taskSpec) cardOf(name string) *argGroup {
	for i := range s.Groups {
		if s.Groups[i].asks(name) {
			return &s.Groups[i]
		}
	}

	return nil
}

// special are the arguments its cards of information, of exchange and of
// encoding read themselves.
func (s *taskSpec) special() set.Set[string] {
	out := set.Of[string]()

	for i := range s.Groups {
		for name := range s.Groups[i].own() {
			out.Insert(name)
		}
	}

	return out
}

// arg is the index of an argument among those of the type (args), -1 for a
// name it does not have.
func (s *taskSpec) arg(name string) int {
	i := 0

	for arg := range s.args() {
		if arg.Name == name {
			return i
		}

		i++
	}

	return -1
}

func pathArg(required bool) argSpec { return argSpec{Name: "path", Kind: argText, Required: required} }

func textArg(name string, required bool) argSpec {
	return argSpec{Name: name, Kind: argText, Required: required}
}

func wideArg(name string, required bool) argSpec {
	return argSpec{Name: name, Kind: argText, Required: required, Wide: true}
}

func boolArg(name string) argSpec { return argSpec{Name: name, Kind: argBool} }

func durationArg(name string) argSpec { return argSpec{Name: name, Kind: argDuration} }

func refArg(name string, kind refKind, required bool) argSpec {
	return argSpec{Name: name, Kind: argRef, Ref: kind, Required: required}
}

// choiceArg is a required choice; an optional one sets its empty choice (None).
func choiceArg(name string, list func() []choiceValue) argSpec {
	return argSpec{Name: name, Kind: argChoice, Required: true, Choices: list}
}

func keysOf(keys func() []string) func() []choiceValue {
	return func() []choiceValue { return choiceValues(keys()) }
}

// transcodeChoices are values of a record argument of TRANSCODE, each with
// its label under task_types.transcode.<kind> (by the value in lower case).
func transcodeChoices(kind string, values ...string) func() []choiceValue {
	return func() []choiceValue {
		out := make([]choiceValue, 0, len(values))
		for _, v := range values {
			out = append(out, choiceValue{Value: v, Key: "task_types.transcode." + kind + "." + strings.ToLower(v)})
		}

		return out
	}
}

// transcodeCharsets are the character sets of the TRANSCODE task, each with
// the key of what it is for.
func transcodeCharsets() []choiceValue {
	charsets := tasks.TranscodeRegistry().List()

	out := make([]choiceValue, 0, len(charsets))
	for _, charset := range charsets {
		out = append(out, choiceValue{Value: charset.Name, Key: charsetKeyPrefix + charsetKey(charset.Name)})
	}

	return out
}

// The record arguments of TRANSCODE&REFORMAT and REFORMAT: how the records of
// the source file are laid out (recordArgs), then those of the file produced
// (outputArgs). The first task converts the whole file and lays the result out
// as the source by default; the second has nothing to do without records on
// both sides, which it requires.
func recordArgs(required bool) []argSpec {
	records := argSpec{
		Name: "records", Kind: argChoice, Required: required,
		Choices: transcodeChoices("records", "lines", "fixed", "rdw", "articles"),
	}

	if !required {
		records.None = "task_types.transcode.records_none"
	}

	return []argSpec{
		records,
		{
			Name: "recordLength", Kind: argInt, Required: true, Min: 1, Max: maxRecordLength,
			When: &argWhen{Arg: "records", Value: "fixed"}, Exclusive: true,
		},
		{Name: "trimPadding", Kind: argBool, When: &argWhen{Arg: "records", Value: "fixed"}, Exclusive: true},
	}
}

func outputArgs(required bool) []argSpec {
	output := argSpec{
		Name: "outputRecords", Kind: argChoice, Required: required,
		Choices: transcodeChoices("output", "none", "lines", "fixed", "rdw"),
	}

	if !required {
		output.None = "task_types.transcode.output_same"
	}

	return []argSpec{
		output,
		{
			Name: "outputSeparator", Kind: argChoice, None: "task_types.transcode.separator_lf",
			Choices: transcodeChoices("separator", "CRLF", "NEL"),
			When:    &argWhen{Arg: "outputRecords", Value: "lines"}, Exclusive: true,
		},
		{
			Name: "outputLength", Kind: argInt, Required: true, Min: 1, Max: maxRecordLength,
			When: &argWhen{Arg: "outputRecords", Value: "fixed"}, Exclusive: true,
		},
		{Name: "truncate", Kind: argBool, When: &argWhen{Arg: "outputRecords", Value: "fixed rdw"}, Exclusive: true},
	}
}

// execGroups: the program and its arguments, its time limit; the program and
// the limit make the folded line of the task.
func execGroups() []argGroup {
	program := pathArg(true)
	program.Summary = true

	return []argGroup{
		group("program", program, wideArg("args", false)),
		group("execution", argSpec{Name: "delay", Kind: argDuration, Millis: true, Summary: true}),
	}
}

// encodingGroup is the card of the encoding of TRANSCODE and of
// TRANSCODE&REFORMAT: the character sets of the two sides, which the card
// reads itself, and whether to substitute what the target cannot hold.
func encodingGroup() argGroup {
	return argGroup{
		Title: "encoding", Kind: groupEncoding,
		Args: []argSpec{
			choiceArg(encodingFrom, transcodeCharsets), choiceArg(encodingTo, transcodeCharsets), boolArg("substitute"),
		},
	}
}

// producedGroup is the card of the file a task of cryptography produces, and
// whether it keeps the original one.
func producedGroup() argGroup {
	return group("produced", textArg("outputFile", false), boolArg("keepOriginal"))
}

// The families of the former tasks page, in its order.
const (
	familyFiles      = "fileOperations"
	familyExec       = "executables"
	familyTransfer   = "transfer"
	familyAlteration = "fileAlterations"
	familyArchive    = "archiving"
	familyNetwork    = "network"
	familyCrypto     = "crypto"

	maxCompression  = 9
	maxAttempts     = 127   // the attempts of a transfer are an int8
	maxRecordLength = 32760 // the longest record of TRANSCODE, as z/OS bounds it

	// The columns of a card: two fields side by side, or three short ones.
	twoColumns   = 2
	threeColumns = 3
)

// taskSpecs are the 30 types of task, grouped by family; the families and
// the tasks of each one come in the order of the former tasks page.
// The cards of TRANSFER follow the page that adds a transfer.
//
//nolint:gochecknoglobals,funlen // reference data of the screen
var taskSpecs = []taskFamily{
	{
		Name: familyFiles,
		Tasks: []taskSpec{
			{
				Type: tasks.Copy, Slug: "copy",
				Groups: []argGroup{group("", pathArg(true))},
			}, {
				Type: tasks.CopyRename, Slug: "copyrename",
				Groups: []argGroup{group("", pathArg(true))},
			}, {
				Type: tasks.Move, Slug: "move",
				Groups: []argGroup{group("", pathArg(true))},
			}, {
				Type: tasks.MoveRename, Slug: "moverename",
				Groups: []argGroup{group("", pathArg(true))},
			}, {
				Type: tasks.Delete, Slug: "delete",
			}, {
				Type: tasks.RemoteDelete, Slug: "remotedelete",
				Groups: []argGroup{
					group("target", pathArg(false), boolArg("recursive")),
					group("execution", durationArg("timeout")),
				},
			}, {
				Type: tasks.Chmod, Slug: "chmod",
				Groups: []argGroup{
					group("", argSpec{Name: "perms", Kind: argOctal, Required: true}),
				},
			},
		},
	}, {
		Name: familyExec,
		Tasks: []taskSpec{
			{
				Type: tasks.Exec, Slug: "exec",
				Groups: execGroups(),
			}, {
				Type: tasks.ExecMove, Slug: "execmove",
				Groups: execGroups(),
			}, {
				Type: tasks.ExecOutput, Slug: "execoutput",
				Groups: execGroups(),
			}, {
				Type: tasks.UpdateConf, Slug: "updateconf",
				Groups: []argGroup{group("", textArg("zipFile", false))},
			},
		},
	}, {
		Name: familyTransfer,
		Tasks: []taskSpec{
			{
				Type: tasks.Rename, Slug: "rename",
				Groups: []argGroup{group("", pathArg(true))},
			}, {
				Type: tasks.Transfer, Slug: "transfer",
				Groups: []argGroup{
					group("file", textArg("file", true), textArg("output", false)),
					{
						Title: "exchange", Kind: groupExchange,
						Args: []argSpec{
							refArg("to", refPartner, false), refArg("from", refPartner, false),
							refArg("as", refRemoteAccount, true),
							refArg("using", refClient, true), // required by the form, the product falling back on a client of the protocol
							refArg("rule", refRule, true),
						},
					},
					infoGroup(),
					{
						Title: "retries", Note: "transfers.form.retries_hint", Columns: threeColumns,
						Args: []argSpec{
							{Name: "nbOfAttempts", Kind: argInt, Min: 0, Max: maxAttempts},
							{Name: "firstRetryDelay", Kind: argDuration, Seconds: true},
							{Name: "retryIncrementFactor", Kind: argDecimal, Float32: true},
						},
					},
					group("execution",
						argSpec{
							Name: "synchronous", Kind: argBool,
							Modes: [2]string{"task_types.choice.async", "task_types.choice.sync"},
						},
						argSpec{
							Name: "timeout", Kind: argDuration, Seconds: true,
							When: &argWhen{Arg: "synchronous", Value: trueValue},
						},
					),
				},
			}, {
				Type: tasks.Preregister, Slug: "preregister",
				Groups: []argGroup{
					group("file",
						textArg("file", true),
						choiceArg("isSend", func() []choiceValue {
							return []choiceValue{{"true", "task_types.choice.send"}, {"false", "task_types.choice.receive"}}
						}),
					),
					group("rule_account",
						refArg("rule", refRule, true),
						refArg("server", refServer, true),
						refArg("account", refLocalAccount, true),
					),
					group("validity", durationArg("validFor")),
					infoGroup(),
				},
			}, {
				// SETINFO: its free keys and values are the rows of the card of the
				// transfer information; the argument of the pairs names them.
				Type: tasks.SetInfo, Slug: "setinfo",
				Groups: []argGroup{{
					Title: "infos", Kind: groupInfos,
					Args: []argSpec{{Name: "pairs", Kind: argPairs}},
				}},
			},
		},
	}, {
		Name: familyAlteration,
		Tasks: []taskSpec{
			{
				Type: tasks.Transcode, Slug: "transcode",
				Groups: []argGroup{encodingGroup()},
			}, {
				Type: tasks.TranscodeAndReformat, Slug: "transcode_reformat",
				Groups: []argGroup{
					encodingGroup(),
					group("source_file", recordArgs(false)...),
					{
						Title: "converted_file", Args: outputArgs(false),
						When: &argWhen{Arg: "records", Value: "lines fixed rdw articles"},
					},
				},
			}, {
				Type: tasks.Reformat, Slug: "reformat",
				Groups: []argGroup{
					group("source_file", append(
						[]argSpec{{Name: "charset", Kind: argCharset, Required: true, Wide: true}},
						recordArgs(true)...,
					)...),
					group("produced", outputArgs(true)...),
				},
			}, {
				Type: tasks.ChangeNewline, Slug: "chnewline",
				Groups: []argGroup{group("", textArg("from", true), textArg("to", true))},
			},
		},
	}, {
		Name: familyArchive,
		Tasks: []taskSpec{
			{
				Type: tasks.Archive, Slug: "archive",
				Groups: []argGroup{
					group("files", wideArg("files", true)),
					group("archive",
						textArg("outputPath", true),
						argSpec{Name: "compressionLevel", Kind: argInt, Min: 0, Max: maxCompression},
					),
				},
			}, {
				Type: tasks.Extract, Slug: "extract",
				Groups: []argGroup{group("", textArg("archive", false), textArg("outputDir", true))},
			},
		},
	}, {
		Name: familyNetwork,
		Tasks: []taskSpec{
			{
				Type: tasks.Icap, Slug: "icap",
				Groups: []argGroup{
					group("icap_server",
						argSpec{Name: "uploadURL", Kind: argICAP, Required: true, Wide: true},
						durationArg("timeout"), boolArg("useTLS"),
					),
					group("file", boolArg("allowFileModifications")),
					group("refused",
						argSpec{
							Name: "onError", Kind: argChoice,
							None: "task_types.choice.icap_nothing",
							Choices: func() []choiceValue {
								return []choiceValue{
									{tasks.IcapOnErrorDelete, "task_types.choice.icap_delete"},
									{tasks.IcapOnErrorMove, "task_types.choice.icap_move"},
								}
							},
						},
						argSpec{
							Name: "onErrorMovePath", Kind: argText, Required: true,
							When: &argWhen{Arg: "onError", Value: tasks.IcapOnErrorMove},
						},
					),
				},
			}, {
				Type: tasks.Email, Slug: "email",
				Groups: []argGroup{
					group("sending", refArg("sender", refSMTP, true), refArg("template", refTemplate, true)),
					group("recipients",
						argSpec{Name: "recipients", Kind: argText, Required: true, Wide: true, Check: gui.CheckEmails},
					),
				},
			}, {
				Type: tasks.SendMessage, Slug: "sendmessage",
				Groups: []argGroup{
					group("recipient",
						refArg("partner", refPartner, true), refArg("account", refRemoteAccount, true),
						refArg("client", refClient, true),
					),
					group("message", wideArg("message", false)),
				},
			},
		},
	}, {
		Name: familyCrypto,
		Tasks: []taskSpec{
			{
				Type: tasks.Encrypt, Slug: "encrypt",
				Groups: []argGroup{
					group("encryption",
						choiceArg("method", keysOf(tasks.EncryptMethods.Keys)), refArg("keyName", refKey, true),
					),
					producedGroup(),
				},
			}, {
				Type: tasks.Decrypt, Slug: "decrypt",
				Groups: []argGroup{
					group("decryption",
						choiceArg("method", keysOf(tasks.DecryptMethods.Keys)), refArg("keyName", refKey, true),
					),
					producedGroup(),
				},
			}, {
				Type: tasks.Sign, Slug: "sign",
				Groups: []argGroup{
					group("signature",
						choiceArg("method", keysOf(tasks.SignMethods.Keys)), refArg("keyName", refKey, true),
					),
					group("produced", textArg("outputFile", false)),
				},
			}, {
				Type: tasks.Verify, Slug: "verify",
				Groups: []argGroup{
					group("verification",
						choiceArg("method", keysOf(tasks.VerifyMethods.Keys)), refArg("keyName", refKey, true),
						textArg("signatureFile", true),
					),
				},
			}, {
				Type: tasks.EncryptAndSign, Slug: "encrypt_sign",
				Groups: []argGroup{
					group("method_keys",
						choiceArg("method", keysOf(tasks.EncryptSignMethods.Keys)),
						refArg("encryptKeyName", refKey, true), refArg("signKeyName", refKey, true),
					),
					producedGroup(),
				},
			}, {
				Type: tasks.DecryptAndVerify, Slug: "decrypt_verify",
				Groups: []argGroup{
					group("method_keys",
						choiceArg("method", keysOf(tasks.DecryptVerifyMethods.Keys)),
						refArg("decryptKeyName", refKey, true), refArg("verifyKeyName", refKey, true),
					),
					producedGroup(),
				},
			},
		},
	},
}

// check is the type the kit checks an argument against: its own, or the one
// of its kind (a duration not asked in seconds, permissions).
func (a *argSpec) check() gui.Check {
	switch {
	case a.Check != "":
		return a.Check
	case a.Kind == argDuration && !a.Seconds:
		return gui.CheckDuration
	case a.Kind == argOctal:
		return gui.CheckOctal
	}

	return ""
}

// number is the number field of a whole or decimal argument: its bounds and
// its step, as the browser checks them and the server reads them.
func (a *argSpec) number() *protoform.Number {
	return &protoform.Number{Decimal: a.Kind == argDecimal, Float32: a.Float32, Min: a.Min, Max: a.Max, Step: a.Step}
}

// specOf is the description of a type of task, nil for a type the screen
// does not know (a task saved by a newer version, say).
func specOf(typ string) *taskSpec {
	for spec := range allSpecs() {
		if spec.Type == typ {
			return spec
		}
	}

	return nil
}

// allSpecs are the descriptions of every type of task, family by family, in
// the order of taskSpecs. Nothing is copied: the tasks are read where they
// are (utils.Count tells how many there are).
func allSpecs() iter.Seq[*taskSpec] {
	return func(yield func(*taskSpec) bool) {
		for i := range taskSpecs {
			for j := range taskSpecs[i].Tasks {
				if !yield(&taskSpecs[i].Tasks[j]) {
					return
				}
			}
		}
	}
}

// anyHas says whether one of the types of task has a card of the kind.
func anyHas(specs iter.Seq[*taskSpec], kind groupKind) bool {
	for spec := range specs {
		if spec.has(kind) {
			return true
		}
	}

	return false
}
