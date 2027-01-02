package app

import (
	"encoding/json"
	"os"
)

// TestDialogsEnv names a JSON file that answers the native file dialogs, so
// an automated UI test can "pick" a folder or a file. Nothing can click a
// native dialog from a test. The file is read each time a dialog would open,
// so a test rewrites it before the click that opens one:
//
//	{"openFolder": "/tmp/ws", "openFiles": ["/tmp/ws/a.http"], "save": "/tmp/ws/new.http"}
//
// A key that is missing still opens the real dialog. Unset (the normal case)
// changes nothing.
const TestDialogsEnv = "RAWREQUEST_TEST_DIALOGS"

type testDialogs struct {
	OpenFolder      *string  `json:"openFolder"`
	OpenFiles       []string `json:"openFiles"`
	Save            *string  `json:"save"`
	ImportFiles     []string `json:"importFiles"`
	ImportDirectory *string  `json:"importDirectory"`
}

func readTestDialogs() *testDialogs {
	path := os.Getenv(TestDialogsEnv)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var answers testDialogs
	if json.Unmarshal(data, &answers) != nil {
		return nil
	}
	return &answers
}
