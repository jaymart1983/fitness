package domain

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
)

type aiScopeContextKey struct{}

type aiCallScope struct {
	UserID   string
	ThreadID string
}

// withAIScope attaches explicit per-user and optional thread scope for background AI calls
// (such as chat reply drafting) where no HTTP request auth user is in ctx.
func withAIScope(ctx context.Context, userID, threadID string) context.Context {
	return context.WithValue(ctx, aiScopeContextKey{}, aiCallScope{
		UserID:   strings.TrimSpace(userID),
		ThreadID: strings.TrimSpace(threadID),
	})
}

func resolveAIScope(ctx context.Context) (userID, threadID string) {
	if ctx == nil {
		return "", ""
	}
	if sc, ok := ctx.Value(aiScopeContextKey{}).(aiCallScope); ok {
		userID = sc.UserID
		threadID = sc.ThreadID
	}
	if userID == "" {
		if u, ok := auth.UserFromContext(ctx); ok && u != nil {
			userID = strings.TrimSpace(u.ID)
		}
	}
	return userID, threadID
}

// GeminiClient performs multimodal equipment scanning, form evaluation, and
// trainer-style chat reply drafting via platform/pkg/ai (AI_PROVIDER=agy with
// automatic Gemini REST fallback).
type GeminiClient struct {
	APIKey     string
	Model      string
	AppSlug    string
	AIConfig   ai.Config
	HTTPClient *http.Client
}

// NewGeminiClient constructs a GeminiClient (falls back to helpful structured heuristics if no AI provider is configured).
func NewGeminiClient(apiKey, model string) *GeminiClient {
	if strings.TrimSpace(model) == "" {
		model = ai.DefaultGeminiModel
	}
	return &GeminiClient{
		APIKey:     strings.TrimSpace(apiKey),
		Model:      model,
		AppSlug:    "fitness",
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// NewGeminiClientFromConfig constructs a GeminiClient backed by platform/pkg/ai configuration
// (supporting AI_PROVIDER=agy, AI_BRIDGE_URL/AI_BRIDGE_TOKEN, and GEMINI_API_KEY fallback).
func NewGeminiClientFromConfig(cfg *config.Config) *GeminiClient {
	aiCfg := ai.FromPlatformConfig(cfg)
	appSlug := aiCfg.AppSlug
	if appSlug == "" {
		appSlug = "fitness"
	}
	model := aiCfg.GeminiModel
	if model == "" {
		model = ai.DefaultGeminiModel
	}
	return &GeminiClient{
		APIKey:     aiCfg.GeminiAPIKey,
		Model:      model,
		AppSlug:    appSlug,
		AIConfig:   aiCfg,
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
	}
}

func (g *GeminiClient) effectiveAIConfig() ai.Config {
	base := ai.LoadConfig()
	if g == nil {
		return base
	}
	out := base
	if strings.TrimSpace(g.AIConfig.Provider) != "" {
		out.Provider = g.AIConfig.Provider
	}
	if strings.TrimSpace(g.AIConfig.BridgeURL) != "" {
		out.BridgeURL = g.AIConfig.BridgeURL
	}
	if strings.TrimSpace(g.AIConfig.BridgeToken) != "" {
		out.BridgeToken = g.AIConfig.BridgeToken
	}
	if strings.TrimSpace(g.AIConfig.GeminiAPIKey) != "" {
		out.GeminiAPIKey = g.AIConfig.GeminiAPIKey
	}
	if strings.TrimSpace(g.APIKey) != "" {
		out.GeminiAPIKey = strings.TrimSpace(g.APIKey)
	}
	if strings.TrimSpace(g.AIConfig.GeminiModel) != "" {
		out.GeminiModel = g.AIConfig.GeminiModel
	}
	if strings.TrimSpace(g.Model) != "" {
		out.GeminiModel = strings.TrimSpace(g.Model)
	}
	if strings.TrimSpace(g.AIConfig.GeminiBaseURL) != "" {
		out.GeminiBaseURL = g.AIConfig.GeminiBaseURL
	}
	if strings.TrimSpace(g.AppSlug) != "" {
		out.AppSlug = g.AppSlug
	} else if out.AppSlug == "" {
		out.AppSlug = "fitness"
	}
	return out
}

// IsConfigured reports whether either AI_PROVIDER=agy (bridge) or GEMINI_API_KEY is configured.
func (g *GeminiClient) IsConfigured() bool {
	if g == nil {
		return ai.IsConfigured("")
	}
	if g.effectiveAIConfig().IsConfigured() {
		return true
	}
	return ai.IsConfigured(g.APIKey)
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

// AnalyzeEquipmentMedia uses multimodal AI vision to extract a structured equipment inventory
// from one or more gym photos or walkthrough videos so clients never have to type it manually.
func (g *GeminiClient) AnalyzeEquipmentMedia(ctx context.Context, blobs []MediaBlob, notes string) ([]DetectedEquipment, error) {
	if !g.IsConfigured() {
		return []DetectedEquipment{
			{Name: "Adjustable Dumbbells", Category: "Free Weights", Details: "Detected from uploaded gym media (configure AI_PROVIDER=agy or GEMINI_API_KEY for live vision parsing)"},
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
	if !g.IsConfigured() {
		cueText := "neutral spine, controlled tempo, full range of motion"
		if len(cues) > 0 {
			cueText = strings.Join(cues, "; ")
		}
		return fmt.Sprintf(
			"**AI Form Check Summary (%s)**\n\n- **Strengths:** Consistent setup and stable base.\n- **Cues to Watch:** Focus on %s.\n- **Suggested Trainer Follow-Up:** Ask how the last 2 reps felt and consider a slight load adjustment if bracing broke down.\n\n*(Configure AI_PROVIDER=agy or GEMINI_API_KEY for live multimodal video/photo form analysis.)*",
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
	if !g.IsConfigured() {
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
	payloadBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}

	effCfg := g.effectiveAIConfig()
	appSlug := effCfg.AppSlug
	if appSlug == "" {
		appSlug = "fitness"
	}
	userID, threadID := resolveAIScope(ctx)

	raw, err := ai.DoGeminiGenerateContent(ctx, ai.GeminiCallOptions{
		Config:       effCfg,
		AppSlug:      appSlug,
		UserID:       userID,
		ThreadID:     threadID,
		GeminiAPIKey: effCfg.GeminiAPIKey,
		HTTPClient:   g.HTTPClient,
	}, g.Model, payloadBytes)
	if err != nil {
		return "", err
	}
	text, err := ai.ExtractGeminiText(raw.Body)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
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
