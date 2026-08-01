package googlehealth

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultRedirectURI = "http://localhost:8089/callback"

// Config contains credentials and local paths used by the CLI.
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	TokenPath    string
}

// LoadConfig loads dotenv values without modifying the process environment.
// Existing environment variables take precedence over values in the file.
func LoadConfig(envFile string) (Config, error) {
	values := map[string]string{}
	if envFile != "" {
		loaded, err := readDotenv(envFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("read dotenv file: %w", err)
		}
		values = loaded
	}
	lookup := func(key string) string {
		if value, ok := os.LookupEnv(key); ok {
			return value
		}
		return values[key]
	}
	tokenPath := lookup("FITBITCTL_TOKEN_PATH")
	if tokenPath == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return Config{}, fmt.Errorf("find user config directory: %w", err)
		}
		tokenPath = filepath.Join(configDir, "fitbitctl", "token.json")
	}
	expanded, err := ExpandPath(tokenPath)
	if err != nil {
		return Config{}, err
	}
	redirectURI := lookup("FITBITCTL_REDIRECT_URI")
	if redirectURI == "" {
		redirectURI = DefaultRedirectURI
	}
	return Config{
		ClientID:     strings.TrimSpace(lookup("FITBITCTL_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(lookup("FITBITCTL_CLIENT_SECRET")),
		RedirectURI:  strings.TrimSpace(redirectURI),
		TokenPath:    expanded,
	}, nil
}

// ExpandPath expands a leading tilde and returns an absolute clean path.
func ExpandPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("token path must not be empty")
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find user home directory: %w", err)
		}
		path = filepath.Join(home, strings.TrimLeft(path[1:], `/\`))
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", path, err)
	}
	return filepath.Clean(absolute), nil
}

func readDotenv(path string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	values := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("invalid line %q", scanner.Text())
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("empty key in line %q", scanner.Text())
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return values, nil
}
