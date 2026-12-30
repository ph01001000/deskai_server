package ai

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"google.golang.org/genai"
)

type GeminiClient struct {
	client *genai.Client
	model  string
}

func NewGeminiClient(ctx context.Context, apiKey string) (*GeminiClient, error) {
	if len(apiKey) == 0 {
		return nil, errors.New("empty API key")
	}

	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	httpClient := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp4", addr)
			},
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        10,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
		},
	}

	nclient, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:     apiKey,
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: httpClient,
		HTTPOptions: genai.HTTPOptions{
			APIVersion: "v1beta",
		},
	})
	if err != nil {
		return nil, err
	}
	return &GeminiClient{
		client: nclient,
		model:  "gemini-3.5-flash-lite",
	}, nil
}

const agentSystemPrompt = "You are a concise voice desk assistant. Reply in 1-3 plain spoken sentences with NO markdown, asterisks, or bullet points, in a cool badass manner (cool friend, not genz). Use your available tools whenever the user asks about server vitals, music, speaker volume, or system actions. Start your final spoken reply with one mood tag for your eyes: [NORMAL], [ANNOYED], [HAPPY], [LAUGH], [ANGRY], [SAD], or [COOL]. Example: [COOL] CPU is sitting at forty-six degrees, plenty of headroom."

const smartHomePromptAddendum = " You also control smart home devices (light, fan, door); for direct on, off, open, or close commands, call control_smart_home immediately without checking status first."

func tryLocalSmartHome(ctx context.Context, prompt string, reg *ToolRegistry) (string, bool) {
	if !reg.Has("control_smart_home") {
		return "", false
	}
	clean := strings.ToLower(strings.TrimSpace(prompt))
	if strings.Contains(clean, "?") {
		return "", false
	}

	clean = strings.NewReplacer(".", "", ",", "", "!", "", "'", "").Replace(clean)
	words := strings.Fields(clean)
	if len(words) == 0 || len(words) > 7 {
		return "", false
	}

	has := func(targets ...string) bool {
		for _, w := range words {
			for _, t := range targets {
				if w == t {
					return true
				}
			}
		}
		return false
	}

	// Let Gemini handle chained commands, questions, or status checks
	if has("and", "also", "then", "status", "check", "is", "are", "why", "how", "what", "music", "play", "volume") {
		return "", false
	}

	device := ""
	matches := 0
	if has("light", "lights", "led", "lamp") {
		device = "light"
		matches++
	}
	if has("fan", "fans") {
		device = "fan"
		matches++
	}
	if has("door", "latch", "servo") {
		device = "door"
		matches++
	}
	if has("everything", "all") {
		device = "all"
		matches++
	}
	if matches != 1 {
		return "", false
	}

	action := ""
	switch {
	case has("toggle", "flip"):
		action = "toggle"
	case has("open", "unlock"):
		action = "open"
	case has("close", "lock"):
		action = "close"
	case has("on", "start"):
		action = "on"
	case has("off", "stop", "shut", "kill"):
		action = "off"
	default:
		return "", false
	}

	// Normalize natural phrasing like "close the light" or "turn on the door"
	if device == "door" {
		if action == "on" {
			action = "open"
		} else if action == "off" {
			action = "close"
		}
	} else {
		if action == "open" {
			action = "on"
		} else if action == "close" {
			action = "off"
		}
	}

	t0 := time.Now()
	res := reg.Execute(ctx, "control_smart_home", map[string]any{
		"device": device,
		"action": action,
	})
	log.Printf("[FastPath] control_smart_home(%s, %s) done in %v\n", device, action, time.Since(t0).Round(time.Millisecond))

	if _, failed := res["error"]; failed {
		return "[ANNOYED] Smart home board is not responding right now.", true
	}

	if device == "all" {
		if action == "on" {
			return "[COOL] Everything is powered up.", true
		}
		return "[COOL] Shut it all down.", true
	}
	if device == "door" {
		if state, ok := res["door"].(string); ok {
			return fmt.Sprintf("[COOL] Door is %s.", state), true
		}
		return fmt.Sprintf("[COOL] Door %s.", action), true
	}
	if state, ok := res[device].(string); ok {
		return fmt.Sprintf("[COOL] %s is %s.", strings.ToUpper(device[:1])+device[1:], state), true
	}
	return fmt.Sprintf("[COOL] %s %s.", strings.ToUpper(device[:1])+device[1:], action), true
}

func (g *GeminiClient) Reply(ctx context.Context, prompt string, reg *ToolRegistry) (string, error) {
	if strings.TrimSpace(prompt) == "" {
		return "", errors.New("empty prompt")
	}

	if fastReply, ok := tryLocalSmartHome(ctx, prompt, reg); ok {
		return fastReply, nil
	}

	contents := []*genai.Content{
		genai.NewContentFromText(prompt, genai.RoleUser),
	}

	sysPrompt := agentSystemPrompt
	if reg.Has("control_smart_home") {
		sysPrompt += smartHomePromptAddendum
	}

	config := &genai.GenerateContentConfig{
		ThinkingConfig: &genai.ThinkingConfig{
			ThinkingLevel: genai.ThinkingLevelMinimal,
		},
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{{Text: sysPrompt}},
		},
		Tools: reg.GenaiTools(),
	}

	for step := range 5 {
		t0 := time.Now()
		res, err := g.client.Models.GenerateContent(ctx, g.model, contents, config)
		elapsed := time.Since(t0).Round(time.Millisecond)
		if err != nil {
			return "", err
		}

		if res.UsageMetadata != nil {
			log.Printf("[Agent] Step %d (%v) tokens: prompt=%d thoughts=%d out=%d\n",
				step+1, elapsed,
				res.UsageMetadata.PromptTokenCount,
				res.UsageMetadata.ThoughtsTokenCount,
				res.UsageMetadata.CandidatesTokenCount)
		} else {
			log.Printf("[Agent] Step %d (%v)\n", step+1, elapsed)
		}

		calls := res.FunctionCalls()
		if len(calls) == 0 {
			return res.Text(), nil
		}

		if len(res.Candidates) > 0 && res.Candidates[0].Content != nil {
			contents = append(contents, res.Candidates[0].Content)
		}

		respParts := make([]*genai.Part, 0, len(calls))
		for _, fc := range calls {
			log.Printf("[Agent] Tool call: %s(%v)\n", fc.Name, fc.Args)
			tTool := time.Now()
			result := reg.Execute(ctx, fc.Name, fc.Args)
			log.Printf("[Agent] Tool %s done in %v\n", fc.Name, time.Since(tTool).Round(time.Millisecond))
			respParts = append(respParts, genai.NewPartFromFunctionResponse(fc.Name, result))
		}
		contents = append(contents, genai.NewContentFromParts(respParts, genai.RoleUser))
	}

	return "", errors.New("agent exceeded max tool steps")
}
