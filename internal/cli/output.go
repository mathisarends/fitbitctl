package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

func (r *Runtime) output(value any, human func() error, optionalFields ...string) error {
	if !r.root.JSON && r.root.Fields == "" {
		return human()
	}
	projected, err := r.projectOutput(value, optionalFields...)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(r.stdout)
	encoder.SetEscapeHTML(false)
	if !r.root.Compact {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(projected)
}

func (r *Runtime) validateOutputFields(shape any) error {
	if r.root.Fields == "" {
		return nil
	}
	_, err := r.projectOutput(shape)
	return err
}

func (r *Runtime) projectOutput(value any, optionalFields ...string) (any, error) {
	projected, err := project(value, r.root.Fields, optionalFields...)
	if err != nil {
		return nil, &commandError{Code: "invalid_fields", Message: err.Error(), ExitCode: 2, Cause: err}
	}
	return projected, nil
}

func writePrettyJSON(writer io.Writer, raw json.RawMessage) error {
	var buffer bytes.Buffer
	if err := json.Indent(&buffer, raw, "", "  "); err != nil {
		return err
	}
	buffer.WriteByte('\n')
	_, err := io.Copy(writer, &buffer)
	return err
}

func normalizeJSON(value any) (any, error) {
	encoded, ok := value.(json.RawMessage)
	if !ok {
		var err error
		encoded, err = json.Marshal(value)
		if err != nil {
			return nil, err
		}
	} else if !json.Valid(encoded) {
		return nil, errors.New("invalid JSON response")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

func project(value any, fieldsCSV string, optionalFields ...string) (any, error) {
	normalized, err := normalizeJSON(value)
	if err != nil || fieldsCSV == "" {
		return normalized, err
	}
	requested := splitCSV(fieldsCSV)
	if len(requested) == 0 {
		return nil, errors.New("--fields must contain at least one field")
	}
	projectMap := func(source map[string]any) (map[string]any, error) {
		valid := make(map[string]bool, len(source)+len(optionalFields))
		for key := range source {
			valid[key] = true
		}
		for _, field := range optionalFields {
			valid[field] = true
		}
		result := make(map[string]any, len(requested))
		for _, field := range requested {
			if !valid[field] {
				keys := make([]string, 0, len(valid))
				for key := range valid {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				return nil, fmt.Errorf("unknown field %q (valid: %s)", field, strings.Join(keys, ", "))
			}
			result[field] = source[field]
		}
		return result, nil
	}
	switch typed := normalized.(type) {
	case map[string]any:
		return projectMap(typed)
	case []any:
		result := make([]any, 0, len(typed))
		for _, item := range typed {
			object, ok := item.(map[string]any)
			if !ok {
				return nil, errors.New("--fields requires JSON objects")
			}
			projected, err := projectMap(object)
			if err != nil {
				return nil, err
			}
			result = append(result, projected)
		}
		return result, nil
	default:
		return nil, errors.New("--fields requires a JSON object or array of objects")
	}
}

func splitCSV(value string) []string {
	var result []string
	seen := map[string]bool{}
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}
	return result
}
