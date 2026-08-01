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

func (r *Runtime) output(value any, human func() error) error {
	if !r.root.JSON && r.root.Fields == "" {
		return human()
	}
	projected, err := project(value, r.root.Fields)
	if err != nil {
		return &commandError{Code: "invalid_fields", Message: err.Error(), ExitCode: 2, Cause: err}
	}
	encoder := json.NewEncoder(r.stdout)
	encoder.SetEscapeHTML(false)
	if !r.root.Compact {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(projected)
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
	if raw, ok := value.(json.RawMessage); ok {
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, err
		}
		return decoded, nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

func project(value any, fieldsCSV string) (any, error) {
	normalized, err := normalizeJSON(value)
	if err != nil || strings.TrimSpace(fieldsCSV) == "" {
		return normalized, err
	}
	requested := splitCSV(fieldsCSV)
	if len(requested) == 0 {
		return nil, errors.New("--fields must contain at least one field")
	}
	projectMap := func(source map[string]any) (map[string]any, error) {
		valid := make([]string, 0, len(source))
		for key := range source {
			valid = append(valid, key)
		}
		sort.Strings(valid)
		result := make(map[string]any, len(requested))
		for _, field := range requested {
			value, ok := source[field]
			if !ok {
				return nil, fmt.Errorf("unknown field %q (valid: %s)", field, strings.Join(valid, ", "))
			}
			result[field] = value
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
