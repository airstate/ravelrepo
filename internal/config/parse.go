package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/social-square/ravel/internal/diag"
)

// Load reads and validates the config file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, diag.New(diag.CodeConfigNotFound, "%s not found", path).
			WithSuggestion("run ravel from inside a checkout that has %s at its root", FileName)
	}
	if err != nil {
		return nil, diag.New(diag.CodeEnvironment, "read %s: %v", path, err).Wrap(err)
	}
	config, err := Parse(path, data)
	if err != nil {
		return nil, err
	}
	if err := Validate(config); err != nil {
		return nil, err
	}
	return config, nil
}

// Parse decodes JSONC into a Config. It reports unknown and duplicate keys
// with their line numbers; it does not run the semantic checks in Validate.
func Parse(path string, data []byte) (*Config, error) {
	tree, err := hujson.Parse(data)
	if err != nil {
		return nil, diag.New(diag.CodeConfigSyntax, "%v", err).At(path, 0)
	}
	lines := map[string]int{}
	if err := checkKeys(path, data, tree, reflect.TypeFor[Config](), "", lines); err != nil {
		return nil, err
	}
	tree.Standardize()
	standard := tree.Pack()

	decoder := json.NewDecoder(bytes.NewReader(standard))
	decoder.DisallowUnknownFields()
	config := &Config{}
	if err := decoder.Decode(config); err != nil {
		return nil, decodeError(path, data, err)
	}
	config.Path = path
	config.lines = lines
	return config, nil
}

// checkKeys walks the syntax tree and compares each object's keys with the
// json tags of the Go type it decodes into.
func checkKeys(path string, data []byte, value hujson.Value, goType reflect.Type, where string, lines map[string]int) error {
	object, isObject := value.Value.(*hujson.Object)
	if !isObject {
		return nil
	}
	for goType.Kind() == reflect.Pointer {
		goType = goType.Elem()
	}
	seen := map[string]bool{}
	for _, member := range object.Members {
		name := memberName(member)
		line := lineAt(data, member.Name.StartOffset)
		keyPath := joinPath(where, name)
		if seen[name] {
			return diag.New(diag.CodeConfigDuplicate, "%s appears twice", keyPath).At(path, line)
		}
		seen[name] = true
		lines[keyPath] = line

		childType, err := childTypeOf(goType, name)
		if err != nil {
			known := knownKeys(goType)
			return diag.New(diag.CodeConfigUnknownKey, "%s", keyPath).
				WithSuggestion("%s", suggestionFor(name, known)).At(path, line)
		}
		if err := checkKeys(path, data, member.Value, childType, keyPath, lines); err != nil {
			return err
		}
	}
	return nil
}

func childTypeOf(goType reflect.Type, name string) (reflect.Type, error) {
	switch goType.Kind() {
	case reflect.Map:
		return goType.Elem(), nil
	case reflect.Struct:
		for index := range goType.NumField() {
			field := goType.Field(index)
			if jsonName(field) == name {
				return field.Type, nil
			}
		}
		return nil, errors.New("unknown key")
	default:
		return goType, nil
	}
}

func knownKeys(goType reflect.Type) []string {
	if goType.Kind() != reflect.Struct {
		return nil
	}
	keys := []string{}
	for index := range goType.NumField() {
		if name := jsonName(goType.Field(index)); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	slices.Sort(keys)
	return keys
}

func suggestionFor(name string, known []string) string {
	if suggestion := diag.DidYouMean(name, known); suggestion != "" {
		return suggestion
	}
	return "known keys: " + strings.Join(known, ", ")
}

func jsonName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	return name
}

func memberName(member hujson.ObjectMember) string {
	literal, _ := member.Name.Value.(hujson.Literal)
	return literal.String()
}

func joinPath(where, name string) string {
	if where == "" {
		return name
	}
	return where + "." + name
}

// lineAt converts a byte offset into a 1-based line number.
func lineAt(data []byte, offset int) int {
	return bytes.Count(data[:min(offset, len(data))], []byte("\n")) + 1
}

// decodeError maps a json decode failure to a positioned config error.
// hujson's standardized form keeps byte offsets, so offsets map back to the
// original file.
func decodeError(path string, data []byte, err error) error {
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) {
		return diag.New(diag.CodeConfigInvalid, "%s must be %s", typeError.Field, typeError.Type).
			At(path, lineAt(data, int(typeError.Offset)))
	}
	var syntaxError *json.SyntaxError
	if errors.As(err, &syntaxError) {
		return diag.New(diag.CodeConfigSyntax, "%v", err).At(path, lineAt(data, int(syntaxError.Offset)))
	}
	return diag.New(diag.CodeConfigInvalid, "%v", err).At(path, 0)
}

func typeOfTask() reflect.Type { return reflect.TypeFor[Task]() }
