package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const responseTimeLayout = "20060102-150405"

// responsesDirFor is the history folder kept beside a saved .http file.
func responsesDirFor(httpFilePath string) string {
	base := filepath.Base(httpFilePath)
	return filepath.Join(filepath.Dir(httpFilePath), strings.TrimSuffix(base, filepath.Ext(base))+".responses")
}

// ensureResponsesDir creates a private history folder. Responses often hold
// tokens or personal data, so a new folder also ignores itself in git.
func ensureResponsesDir(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o600)
}

// writeResponse stores one response under a unique, sortable UTC name.
func writeResponse(dir, responseJSON string) (string, error) {
	if err := ensureResponsesDir(dir); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format(responseTimeLayout)
	for i := 0; i < 1000; i++ {
		path := filepath.Join(dir, fmt.Sprintf("response-%sZ-%03d.json", stamp, i))
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = file.WriteString(responseJSON)
		return path, errors.Join(err, file.Close())
	}
	return "", errors.New("too many responses saved in one second")
}

// responseTimestamp reads the time from a history file name. Names from older
// versions have no "Z" and are in local time.
func responseTimestamp(name string) string {
	stamp := strings.TrimSuffix(strings.TrimPrefix(name, "response-"), ".json")
	if len(stamp) < len(responseTimeLayout) {
		return ""
	}
	location := time.Local
	if strings.HasPrefix(stamp[len(responseTimeLayout):], "Z") {
		location = time.UTC
	}
	at, err := time.ParseInLocation(responseTimeLayout, stamp[:len(responseTimeLayout)], location)
	if err != nil {
		return ""
	}
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

func (a *App) SaveResponseFile(httpFilePath string, responseJson string) (string, error) {
	if httpFilePath == "" {
		return "", errors.New("no http file path provided")
	}
	return writeResponse(responsesDirFor(httpFilePath), responseJson)
}

func (a *App) SaveResponseFileToRunLocation(fileID string, responseJson string) (string, error) {
	if fileID == "" {
		return "", errors.New("no file id provided")
	}
	return writeResponse(filepath.Join(a.getAppDir(), "responses", a.sanitizeFileID(fileID)+".responses"), responseJson)
}
