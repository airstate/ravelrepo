package config

import (
	"path"
	"slices"
	"strings"

	"github.com/social-square/ravel/internal/diag"
)

// globMeta are the characters that make a path segment a pattern.
const globMeta = "*?[{\\"

// Validate checks the rules that the JSON shape alone cannot express. It
// reports the first problem, in task-name order, so the result is stable.
func Validate(config *Config) error {
	if config.Cache.MaxSizeMB != nil && *config.Cache.MaxSizeMB <= 0 {
		return config.invalid("cache.maxSizeMB", "cache.maxSizeMB must be positive")
	}
	if config.Watch.DebounceMs != nil && *config.Watch.DebounceMs < 0 {
		return config.invalid("watch.debounceMs", "watch.debounceMs must not be negative")
	}
	names := make([]string, 0, len(config.Tasks))
	for name := range config.Tasks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := validateTask(config, name, config.Tasks[name]); err != nil {
			return err
		}
	}
	return nil
}

func validateTask(config *Config, name string, task Task) error {
	where := "tasks." + name
	if err := validateTaskName(name); err != nil {
		return config.invalid(where, "task key %q: %s", name, err)
	}
	for _, dependency := range task.DependsOn {
		if err := validateDependency(dependency); err != nil {
			return config.invalid(where+".dependsOn", "%s: dependsOn %q: %s", name, dependency, err)
		}
	}
	if task.Persistent {
		return validatePersistent(config, name, task)
	}
	switch {
	case task.RerunDependencies != nil:
		return config.invalid(where+".rerunDependencies", "%s: rerunDependencies needs persistent: true", name)
	case task.Restart != RestartNever:
		return config.invalid(where+".restart", "%s: restart needs persistent: true", name)
	case task.StopGraceMs != nil:
		return config.invalid(where+".stopGraceMs", "%s: stopGraceMs needs persistent: true", name)
	}
	if err := validateInputs(config, name, task.Inputs); err != nil {
		return err
	}
	return validateOutputs(config, name, task.Outputs)
}

func validatePersistent(config *Config, name string, task Task) error {
	where := "tasks." + name
	switch {
	case len(task.Outputs) > 0:
		return config.invalid(where+".outputs", "%s: a persistent task has no outputs", name)
	case task.Cache != nil:
		return config.invalid(where+".cache", "%s: a persistent task is never cached", name)
	case task.StopGraceMs != nil && *task.StopGraceMs < 0:
		return config.invalid(where+".stopGraceMs", "%s: stopGraceMs must not be negative", name)
	case len(task.Inputs) > 0 && (task.RerunDependenciesOrDefault() || task.Restart == RestartNever):
		return config.invalid(where+".inputs",
			"%s: a persistent task's own inputs only matter with rerunDependencies: false and a restart mode", name)
	}
	return nil
}

// validateInputs refuses globs that can never match a package-relative
// path: absolute ones, and ones with ., .. or empty segments.
func validateInputs(config *Config, name string, inputs []string) error {
	for _, glob := range inputs {
		pattern := strings.TrimPrefix(glob, "!")
		if pattern == DefaultInput {
			continue
		}
		if pattern == "" || path.IsAbs(pattern) || slices.ContainsFunc(strings.Split(pattern, "/"), func(segment string) bool {
			return segment == "" || segment == "." || segment == ".."
		}) {
			return config.invalid("tasks."+name+".inputs", "%s: input %q must be relative to the package, with no ., .. or empty segments", name, glob)
		}
	}
	return nil
}

func validateOutputs(config *Config, name string, outputs []string) error {
	where := "tasks." + name + ".outputs"
	positive := 0
	for _, glob := range outputs {
		pattern, negated := strings.CutPrefix(glob, "!")
		if !negated {
			positive++
		}
		if _, err := OutputRoot(pattern); err != nil {
			return config.invalid(where, "%s: output %q: %s", name, glob, err)
		}
	}
	if len(outputs) > 0 && positive == 0 {
		return config.invalid(where, "%s: outputs has only exclusions", name)
	}
	return nil
}

// OutputRoot returns the literal leading path of an output glob (dist for
// dist/**, tmp/search-engine for itself), the unit that ravel locks and
// tracks ownership of.
func OutputRoot(pattern string) (string, error) {
	switch {
	case pattern == "":
		return "", errorText("is empty")
	case path.IsAbs(pattern):
		return "", errorText("must be relative to the package")
	case slices.Contains(strings.Split(pattern, "/"), ".."):
		return "", errorText("must not contain ..")
	}
	segments := strings.Split(pattern, "/")
	literal := []string{}
	for _, segment := range segments {
		if segment == "." || segment == "" {
			return "", errorText("must not contain . or empty path segments")
		}
		if strings.ContainsAny(segment, globMeta) {
			break
		}
		literal = append(literal, segment)
	}
	if len(literal) == 0 {
		return "", errorText("must start with a literal directory or file name, such as dist/**")
	}
	return strings.Join(literal, "/"), nil
}

func validateTaskName(name string) error {
	packageName, taskName, scoped := strings.Cut(name, "#")
	switch {
	case scoped && (packageName == "" || taskName == ""):
		return errorText("use task or package#task")
	case strings.ContainsAny(taskName+packageName, " \t"):
		return errorText("must not contain spaces")
	case !scoped && name == "":
		return errorText("is empty")
	}
	return nil
}

func validateDependency(dependency string) error {
	bare := strings.TrimPrefix(dependency, "^")
	if strings.HasPrefix(dependency, "^") && strings.Contains(bare, "#") {
		return errorText("^ cannot be combined with package#task")
	}
	return validateTaskName(bare)
}

func (config *Config) invalid(keyPath, format string, args ...any) error {
	return diag.New(diag.CodeConfigInvalid, format, args...).At(config.Path, config.Line(keyPath))
}

type errorText string

func (text errorText) Error() string { return string(text) }
