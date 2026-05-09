package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// LLMDecision represents the parsed response from the LLM.
type LLMDecision struct {
	Decision string `json:"decision"` // "notify" or "ignore"
	Reason   string `json:"reason"`
	Title    string `json:"title"`
}

// llmRequest is the OpenAI-compatible chat completion request body.
type llmRequest struct {
	Model    string        `json:"model"`
	Messages []llmMessage  `json:"messages"`
}

type llmMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// llmResponse is the OpenAI-compatible chat completion response.
type llmResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// CallLLM sends log lines to an OpenAI-compatible LLM endpoint and returns the decision.
func CallLLM(url, model, apiKey, instruction, context string) (*LLMDecision, error) {
	systemPrompt := fmt.Sprintf(
		"You are a log monitoring assistant. "+
			"The user has requested: %s. "+
			"Analyze the log lines below and decide if the user needs to be notified. "+
			"Respond ONLY with JSON: "+
			`{"decision": "notify"|"ignore", "reason": "...", "title": "..."}. `+
			"No other text.", instruction,
	)

	payload := llmRequest{
		Model: model,
		Messages: []llmMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: fmt.Sprintf("Recent log lines:\n%s", context)},
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	var llmResp llmResponse
	if err := json.Unmarshal(raw, &llmResp); err != nil {
		return nil, fmt.Errorf("parse response JSON: %w", err)
	}

	if len(llmResp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in LLM response")
	}

	content := llmResp.Choices[0].Message.Content
	content = stripCodeFence(content)

	var decision LLMDecision
	if err := json.Unmarshal([]byte(content), &decision); err != nil {
		return nil, fmt.Errorf("parse decision JSON: %w", err)
	}

	return &decision, nil
}

// stripCodeFence removes markdown code fences (```json and ```) around JSON content.
// Handles:
// - Content starting with ```json\n...\n```
// - Content starting with ```\n...\n```  
// - Plain JSON (no fence)
func stripCodeFence(content string) string {
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		lines := strings.Split(content, "\n")
		var filtered []string
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") {
				continue
			}
			filtered = append(filtered, line)
		}
		content = strings.TrimSpace(strings.Join(filtered, "\n"))
	}
	return content
}
