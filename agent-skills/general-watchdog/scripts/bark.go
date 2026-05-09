package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// SendBark sends a push notification through the Bark API.
// Returns true when the server accepts the request (HTTP 200).
func SendBark(token, title, body string) bool {
	url := fmt.Sprintf("https://api.day.app/%s/", token)
	payload := map[string]string{
		"title": title,
		"body":  body,
		"sound": "minuet",
	}
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		daemonLog("Bark notification failed: %s", err)
		return false
	}

	req, err := http.NewRequest("POST", url, bytes.NewReader(jsonBytes))
	if err != nil {
		daemonLog("Bark notification failed: %s", err)
		return false
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		daemonLog("Bark notification failed: %s", err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		return true
	}
	daemonLog("Bark notification failed: status %d", resp.StatusCode)
	return false
}
