package cli

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// flags are the options that never take a value.
var flags = []string{
	"help", "version", "json", "compact", "jsonl", "csv", "all", "yes", "read-only", "dry-run",
	"quiet", "force", "no-retry", "wait", "double-opt-in", "names", "read", "write",
	"allow-writes", "make-default",
}

var shortOptions = map[string]string{"h": "help", "V": "version", "y": "yes", "q": "quiet", "p": "param"}

var shortOption = regexp.MustCompile(`^-([A-Za-z])(=((?s).*))?$`)

var (
	onWords  = []string{"1", "true", "yes", "on"}
	offWords = []string{"0", "false", "no", "off", ""}
)

func isShort(text string) bool {
	m := shortOption.FindStringSubmatch(text)
	return m != nil && shortOptions[m[1]] != ""
}

type option struct {
	key   string // dashes in place of underscores
	value *string
	name  string // as typed
}

// input is the parsed command line: the command, its arguments and its options.
//
// An option is "--name=value" or "--name value". The options listed in flags take no value. In
// option names "-" and "_" are the same, so "--list-id" and "--list_id" both work.
type input struct {
	arguments []string
	options   []option
	used      map[int]bool
}

// parseInput reads the command line without the program name. It returns a *UsageError when an
// option has no value, or a flag was given one.
func parseInput(argv []string) (*input, error) {
	in := &input{used: map[int]bool{}}
	for position := 0; position < len(argv); {
		arg := argv[position]
		position++
		if arg == "--" {
			in.arguments = append(in.arguments, argv[position:]...)
			break
		}

		var value *string
		var name string
		if strings.HasPrefix(arg, "--") && len(arg) > 2 {
			n, rest, equals := strings.Cut(arg[2:], "=")
			name = n
			if equals {
				value = &rest
			}
		} else if m := shortOption.FindStringSubmatch(arg); m != nil && shortOptions[m[1]] != "" {
			name = shortOptions[m[1]]
			if m[2] != "" {
				v := m[3]
				value = &v
			}
		} else {
			in.arguments = append(in.arguments, arg)
			continue
		}

		key := strings.ReplaceAll(name, "_", "-")
		if slices.Contains(flags, key) {
			if value != nil && !slices.Contains(onWords, strings.ToLower(*value)) {
				if slices.Contains(offWords, strings.ToLower(*value)) {
					continue
				}
				return nil, usage(fmt.Sprintf("The option --%s takes no value.", name))
			}
			in.options = append(in.options, option{key: key, name: name})
			continue
		}

		if value == nil {
			if position >= len(argv) {
				return nil, usage(fmt.Sprintf("The option --%s needs a value: --%s=VALUE.", name, name))
			}
			following := argv[position]
			// "--firstname --dry-run": the value was forgotten. Taking the next option as the
			// value would drop a safety flag (--dry-run, --read-only) without a word.
			if strings.HasPrefix(following, "--") || isShort(following) {
				return nil, usage(fmt.Sprintf("The option --%s needs a value, and \"%s\" follows it. "+
					"Write --%s=VALUE (this form also takes a value that starts with a dash).", name, following, name))
			}
			value = &following
			position++
		}
		in.options = append(in.options, option{key: key, value: value, name: name})
	}
	return in, nil
}

// command is the first argument, "" when there is none.
func (in *input) command() string {
	if len(in.arguments) == 0 {
		return ""
	}
	return in.arguments[0]
}

// argument is the argument at a position after the command: 0 is the first one. ok is false
// when there is none.
func (in *input) argument(position int) (string, bool) {
	if position+1 < len(in.arguments) {
		return in.arguments[position+1], true
	}
	return "", false
}

func (in *input) argumentCount() int { return max(0, len(in.arguments)-1) }

func (in *input) flag(name string) bool {
	found := false
	for i, o := range in.options {
		if o.key == name && o.value == nil {
			in.used[i] = true
			found = true
		}
	}
	return found
}

// value is the value of an option, the last one when it was given several times; ok is false
// when it was not given.
func (in *input) value(name string) (string, bool) {
	values := in.values(name)
	if len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

// values are every value of an option that may be repeated.
func (in *input) values(name string) []string {
	var out []string
	for i, o := range in.options {
		if o.key == name && o.value != nil {
			in.used[i] = true
			out = append(out, *o.value)
		}
	}
	return out
}

// remaining are the options no command asked about so far: name as typed, value.
func (in *input) remaining() [][2]string {
	var out [][2]string
	for i, o := range in.options {
		if in.used[i] {
			continue
		}
		v := "true"
		if o.value != nil {
			v = *o.value
		}
		out = append(out, [2]string{o.name, v})
	}
	return out
}

// rejectRemaining refuses the options the command does not know.
func (in *input) rejectRemaining() error {
	if rest := in.remaining(); len(rest) > 0 {
		return usage(fmt.Sprintf(`Unknown option --%s. Run "newsman help %s".`, rest[0][0], in.command()))
	}
	return nil
}
