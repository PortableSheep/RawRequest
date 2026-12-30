package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxHistoryItems = 200

// HistoryItem represents a single history entry derived from a response file.
// This is used internally when loading history from response files.
type HistoryItem struct {
	Timestamp    string                 `json:"timestamp"`
	Method       string                 `json:"method"`
	URL          string                 `json:"url"`
	Status       int                    `json:"status"`
	StatusText   string                 `json:"statusText"`
	ResponseTime float64                `json:"responseTime"`
	ResponseData map[string]interface{} `json:"responseData"`
}

// loadHistoryFromResponsesDir scans the given responses directory and builds
// a history array from individual response JSON files.
func (a *App) loadHistoryFromResponsesDir(responsesDir string) string {
	entries, err := os.ReadDir(responsesDir)
	if err != nil {
		return "[]"
	}

	var files []os.DirEntry
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			files = append(files, entry)
		}
	}
	// Names sort by time; reading only the newest keeps big histories quick.
	if len(files) > maxHistoryItems {
		files = files[len(files)-maxHistoryItems:]
	}

	items := []HistoryItem{}
	for _, entry := range files {
		filePath := filepath.Join(responsesDir, entry.Name())
		data, err := os.ReadFile(filePath)
		if err != nil {
			continue
		}

		var respData map[string]interface{}
		if err := json.Unmarshal(data, &respData); err != nil {
			continue
		}

		// Build history item from response data
		item := HistoryItem{
			ResponseData: respData,
		}

		item.Timestamp = responseTimestamp(entry.Name())

		// Extract method and url from requestPreview or chainItems
		if reqPreview, ok := respData["requestPreview"].(map[string]interface{}); ok {
			if m, ok := reqPreview["method"].(string); ok {
				item.Method = m
			}
			if u, ok := reqPreview["url"].(string); ok {
				item.URL = u
			}
		}
		if item.URL == "" {
			if u, ok := respData["processedUrl"].(string); ok {
				item.URL = u
			}
		}

		// Extract status info
		if s, ok := respData["status"].(float64); ok {
			item.Status = int(s)
		}
		if st, ok := respData["statusText"].(string); ok {
			item.StatusText = st
		}
		if rt, ok := respData["responseTime"].(float64); ok {
			item.ResponseTime = rt
		}

		items = append(items, item)
	}

	// Sort by timestamp descending (newest first)
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Timestamp > items[j].Timestamp
	})

	result, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(result)
}

// LoadFileHistory loads history for a file from the app-specific responses directory.
func (a *App) LoadFileHistory(fileID string) string {
	if fileID == "" {
		return "[]"
	}
	appDir := a.getAppDir()
	safe := a.sanitizeFileID(fileID)
	responsesDir := filepath.Join(appDir, "responses", safe+".responses")
	return a.loadHistoryFromResponsesDir(responsesDir)
}

// LoadFileHistoryFromDir loads history from response files in the given directory.
// For saved .http files, the httpFilePath is provided and we look in {httpFileName}.responses/
func (a *App) LoadFileHistoryFromDir(fileID string, dir string) string {
	if fileID == "" || dir == "" {
		return "[]"
	}
	// Responses are saved under the file's own name, spaces included.
	responsesDir := filepath.Join(dir, filepath.Base(fileID)+".responses")
	if _, err := os.Stat(responsesDir); err != nil {
		responsesDir = filepath.Join(dir, a.sanitizeFileID(fileID)+".responses")
	}
	return a.loadHistoryFromResponsesDir(responsesDir)
}

// LoadFileHistoryFromHttpFile loads history from the .responses folder adjacent to an .http file.
func (a *App) LoadFileHistoryFromHttpFile(httpFilePath string) string {
	if httpFilePath == "" {
		return "[]"
	}
	return a.loadHistoryFromResponsesDir(responsesDirFor(httpFilePath))
}

// LoadFileHistoryFromRunLocation loads history from response files in the app directory.
func (a *App) LoadFileHistoryFromRunLocation(fileID string) string {
	if fileID == "" {
		return "[]"
	}
	appDir := a.getAppDir()
	safe := a.sanitizeFileID(fileID)
	responsesDir := filepath.Join(appDir, "responses", safe+".responses")
	return a.loadHistoryFromResponsesDir(responsesDir)
}

// ClearFileHistory removes stored response files (the history) for a file.
// When httpFilePath is set, the {name}.responses directory adjacent to the
// .http file is removed; the run-location directory is always removed too so
// unsaved-tab history is cleared as well.
func (a *App) ClearFileHistory(fileID string, httpFilePath string) error {
	if fileID == "" && httpFilePath == "" {
		return errors.New("no file id or path provided")
	}

	var firstErr error
	remove := func(dir string) {
		if dir == "" {
			return
		}
		if err := os.RemoveAll(dir); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if httpFilePath != "" {
		dir := filepath.Dir(httpFilePath)
		base := filepath.Base(httpFilePath)
		name := strings.TrimSuffix(base, filepath.Ext(base))
		remove(filepath.Join(dir, name+".responses"))
	}
	if fileID != "" {
		appDir := a.getAppDir()
		safe := a.sanitizeFileID(fileID)
		remove(filepath.Join(appDir, "responses", safe+".responses"))
	}
	return firstErr
}

func (a *App) sanitizeFileID(fileID string) string {
	// Keep history filenames safe + stable across OS/filesystems.
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "-")
	return replacer.Replace(fileID)
}
