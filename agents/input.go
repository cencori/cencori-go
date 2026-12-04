package agents

import (
	"encoding/base64"
	"mime"
	"path/filepath"
	"strings"
)

// Input is what a run starts from: a string, or messages built with Message (for images and files).
type Input any

// InputItem is one message of input. Same shape as OpenAI's Responses input.
type InputItem map[string]any

// Message is a user message from content parts (InputText, Image, File).
func Message(parts ...map[string]any) InputItem {
	content := make([]map[string]any, len(parts))
	copy(content, parts)
	return InputItem{"role": "user", "content": content}
}

// InputText is a text part.
func InputText(text string) map[string]any { return map[string]any{"type": "input_text", "text": text} }

// Image is an image part from a URL or a data URL. detail is "auto", "low", "high" or "".
func Image(url, detail string) map[string]any {
	part := map[string]any{"type": "input_image", "image_url": url}
	if detail != "" {
		part["detail"] = detail
	}
	return part
}

var fileTypes = map[string]string{
	".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".webp": "image/webp", ".gif": "image/gif", ".csv": "text/csv", ".json": "application/json",
	".md": "text/markdown", ".txt": "text/plain",
}

// File is a file part from bytes. PDFs and text files are read on Cencori and given to the model as text.
func File(filename string, data []byte) map[string]any {
	ext := strings.ToLower(filepath.Ext(filename))
	kind := fileTypes[ext]
	if kind == "" {
		kind = mime.TypeByExtension(ext)
	}
	if kind == "" {
		kind = "application/octet-stream"
	}
	return map[string]any{
		"type":      "input_file",
		"filename":  filename,
		"file_data": "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data),
	}
}

// textOf is the text in an input, for guardrails.
func textOf(input Input) string {
	switch v := input.(type) {
	case string:
		return v
	case []InputItem:
		var parts []string
		for _, item := range v {
			parts = append(parts, itemText(item)...)
		}
		return strings.Join(parts, "\n")
	case []map[string]any:
		var parts []string
		for _, item := range v {
			parts = append(parts, itemText(item)...)
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func itemText(item map[string]any) []string {
	switch content := item["content"].(type) {
	case string:
		return []string{content}
	case []map[string]any:
		var out []string
		for _, p := range content {
			if p["type"] == "input_text" {
				if s, ok := p["text"].(string); ok {
					out = append(out, s)
				}
			}
		}
		return out
	case []any:
		var out []string
		for _, raw := range content {
			if p, ok := raw.(map[string]any); ok && p["type"] == "input_text" {
				if s, ok := p["text"].(string); ok {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}
