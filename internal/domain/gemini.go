package domain

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// GeminiClient performs multimodal equipment scanning, form evaluation, and
// trainer-style chat reply drafting via the Gemini REST API.
type GeminiClient struct {
	APIKey     string
	Model      string
	HTTPClient *http.Client
}

// NewGeminiClient constructs a GeminiClient (falls back to helpful structured heuristics if APIKey is empty).
func NewGeminiClient(apiKey, model string) *GeminiClient {
	if strings.TrimSpace(model) == "" {
		model = "gemini-2.5-flash"
	}
	return &GeminiClient{
		APIKey:     strings.TrimSpace(apiKey),
		Model:      model,
		HTTPClient: &http.Client{Timeout: 45 * time.Second},
	}
}

// DetectedEquipment represents one parsed piece of gym/home equipment.
type DetectedEquipment struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Details  string `json:"details"`
}

// MediaBlob pairs raw uploaded media bytes with its detected MIME type.
type MediaBlob struct {
	ContentType string
	Data        []byte
}

// AnalyzeEquipmentMedia uses Gemini multimodal vision to extract a structured equipment inventory
// from one or more gym photos or walkthrough videos so clients never have to type it manually.
func (g *GeminiClient) AnalyzeEquipmentMedia(ctx context.Context, blobs []MediaBlob, notes string) ([]DetectedEquipment, error) {
	if g.APIKey == "" {
		return []DetectedEquipment{
			{Name: "Adjustable Dumbbells", Category: "Free Weights", Details: "Detected from uploaded gym media (set GEMINI_API_KEY for live vision parsing)"},
			{Name: "Flat / Incline Bench", Category: "Benches & Racks", Details: "Standard adjustable weight bench"},
			{Name: "Resistance Bands", Category: "Accessories", Details: "Loop or handle resistance bands"},
		}, nil
	}

	prompt := "You are a strength & conditioning coach inspecting a client's gym or home workout facility photos/videos. " +
		"Identify every distinct piece of fitness equipment visible (e.g., squat rack, adjustable dumbbells with estimated weight range, cable machine, kettlebells, pull-up bar, bench, barbell, treadmill, resistance bands). " +
		"Return ONLY a JSON array of objects with fields: name, category, details."
	if strings.TrimSpace(notes) != "" {
		prompt += "\nClient notes: " + notes
	}

	parts := []map[string]any{{"text": prompt}}
	for _, b := range blobs {
		if len(b.Data) == 0 {
			continue
		}
		ct := b.ContentType
		if ct == "" {
			ct = "image/jpeg"
		}
		parts = append(parts, map[string]any{
			"inline_data": map[string]any{
				"mime_type": ct,
				"data":      base64.StdEncoding.EncodeToString(b.Data),
			},
		})
	}

	text, err := g.generate(ctx, parts, true)
	if err != nil {
		return nil, err
	}
	var items []DetectedEquipment
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &items); err != nil {
		return nil, fmt.Errorf("parse equipment json: %w", err)
	}
	return items, nil
}

// EvaluateFormMedia analyzes a client's workout form photo/video against the workout's coaching cues.
func (g *GeminiClient) EvaluateFormMedia(ctx context.Context, workoutTitle string, cues []string, clientNotes string, blob *MediaBlob) (string, error) {
	if g.APIKey == "" {
		cueText := "neutral spine, controlled tempo, full range of motion"
		if len(cues) > 0 {
			cueText = strings.Join(cues, "; ")
		}
		return fmt.Sprintf(
			"**AI Form Check Summary (%s)**\n\n- **Strengths:** Consistent setup and stable base.\n- **Cues to Watch:** Focus on %s.\n- **Suggested Trainer Follow-Up:** Ask how the last 2 reps felt and consider a slight load adjustment if bracing broke down.\n\n*(Configure GEMINI_API_KEY for live multimodal video/photo form analysis.)*",
			workoutTitle, cueText,
		), nil
	}

	prompt := fmt.Sprintf(
		"You are an AI coaching assistant helping a personal trainer evaluate a client's exercise form for: %s.\n"+
			"Trainer's coaching cues: %s\n"+
			"Client notes: %s\n\n"+
			"Provide a concise, actionable Markdown evaluation for the trainer with 3 sections:\n"+
			"1. **What Looks Good**\n2. **Form Adjustments / Safety Cues**\n3. **Suggested Message to Client**",
		workoutTitle, strings.Join(cues, "; "), clientNotes,
	)

	parts := []map[string]any{{"text": prompt}}
	if blob != nil && len(blob.Data) > 0 {
		ct := blob.ContentType
		if ct == "" {
			ct = "image/jpeg"
		}
		parts = append(parts, map[string]any{
			"inline_data": map[string]any{
				"mime_type": ct,
				"data":      base64.StdEncoding.EncodeToString(blob.Data),
			},
		})
	}
	return g.generate(ctx, parts, false)
}

// DraftTrainerReply generates a response to a client's question modeled on the trainer's
// prior chat history (style/voice), the client's equipment profile, and recent conversation context.
func (g *GeminiClient) DraftTrainerReply(ctx context.Context, trainerPriorReplies []string, clientContext string, recentThread string, incomingMsg string) (string, error) {
	if g.APIKey == "" {
		return fmt.Sprintf(
			"Thanks for the update! Based on your current plan and available equipment, let's adjust today's session slightly so you stay comfortable and consistent. Reply here or tap Video Call if you want me to watch a quick set live. (Re: %q)",
			truncate(incomingMsg, 90),
		), nil
	}

	var sb strings.Builder
	sb.WriteString("You are the AI coaching assistant for a personal trainer. Draft a helpful, concise, encouraging reply to the client's message.\n")
	sb.WriteString("Match the trainer's tone and coaching style shown in their prior replies below.\n\n")
	if len(trainerPriorReplies) > 0 {
		sb.WriteString("=== Trainer's Prior Replies (Style Reference) ===\n")
		for _, r := range trainerPriorReplies {
			sb.WriteString("- " + r + "\n")
		}
		sb.WriteString("\n")
	}
	if clientContext != "" {
		sb.WriteString("=== Client Profile, Program & Available Equipment ===\n")
		sb.WriteString(clientContext + "\n\n")
	}
	if recentThread != "" {
		sb.WriteString("=== Recent Conversation ===\n")
		sb.WriteString(recentThread + "\n\n")
	}
	sb.WriteString("=== New Client Message ===\n")
	sb.WriteString(incomingMsg + "\n\n")
	sb.WriteString("Write ONLY the suggested reply text to send to the client.")

	return g.generate(ctx, []map[string]any{{"text": sb.String()}}, false)
}

func (g *GeminiClient) generate(ctx context.Context, parts []map[string]any, jsonMode bool) (string, error) {
	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", g.Model, g.APIKey)
	reqBody := map[string]any{
		"contents": []map[string]any{
			{"role": "user", "parts": parts},
		},
	}
	if jsonMode {
		reqBody["generationConfig"] = map[string]any{
			"responseMimeType": "application/json",
		}
	}
	raw, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("gemini http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", fmt.Errorf("empty gemini response")
	}
	return strings.TrimSpace(parsed.Candidates[0].Content.Parts[0].Text), nil
}

func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
