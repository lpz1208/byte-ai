package git

import "fmt"

// allowedSubcommands is the set of git subcommands that the Client may execute.
var allowedSubcommands = map[string]bool{
	"init": true, "clone": true, "status": true, "add": true,
	"commit": true, "push": true, "pull": true, "fetch": true,
	"branch": true, "checkout": true, "switch": true,
	"log": true, "diff": true, "show": true, "rev-parse": true,
	"remote": true, "merge": true, "rebase": true, "stash": true,
	"tag": true, "config": true, "ls-files": true,
	"shortlog": true, "blame": true, "describe": true,
}

// dangerousFlagPatterns defines subcommand+flag combinations that are
// blocked by default and require ForceOption to use.
var dangerousFlagPatterns = []struct {
	subcommand string
	flag       string
}{
	{"push", "--force"},
	{"push", "-f"},
	{"push", "--force-with-lease"},
	{"reset", "--hard"},
	{"clean", "-fd"},
	{"clean", "-f"},
	{"checkout", "--"},
	{"branch", "-D"},
}

// shellInjectionPatterns are characters/patterns that indicate shell injection.
var shellInjectionPatterns = []string{
	"&&", "||", ";", "|", "`", "$(", ">", "<", "&",
}

// validateCommand checks that a git command is safe to execute.
// Returns an UnsafeCommandError if the command is rejected.
func validateCommand(subcommand string, args []string, allowForce bool) error {
	if !allowedSubcommands[subcommand] {
		return &UnsafeCommandError{
			Subcommand: subcommand,
			Message:    fmt.Sprintf("git %q is not in the allowed subcommand set", subcommand),
		}
	}

	// Check for dangerous flags.
	if !allowForce {
		for _, df := range dangerousFlagPatterns {
			if subcommand == df.subcommand {
				for _, a := range args {
					if a == df.flag || (len(a) > len(df.flag) && a[:len(df.flag)] == df.flag) {
						return &UnsafeCommandError{
							Subcommand: subcommand,
							Flag:       a,
							Message:    fmt.Sprintf("git %s %s requires ForceOption", subcommand, a),
						}
					}
				}
			}
		}
	}

	// Check for shell injection patterns in all arguments.
	for _, arg := range args {
		for _, pattern := range shellInjectionPatterns {
			if containsPattern(arg, pattern) {
				return &UnsafeCommandError{
					Subcommand: subcommand,
					Flag:       arg,
					Message:    fmt.Sprintf("shell injection pattern %q detected in argument", pattern),
				}
			}
		}
	}

	return nil
}

// containsPattern checks if s contains the given pattern.
func containsPattern(s, pattern string) bool {
	for i := 0; i <= len(s)-len(pattern); i++ {
		if s[i:i+len(pattern)] == pattern {
			return true
		}
	}
	return false
}
