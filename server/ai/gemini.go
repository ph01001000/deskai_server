package ai

import (
	"context"
	"errors"
	"log"
	"strings"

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
	nclient, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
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

func (g *GeminiClient) Reply(ctx context.Context, prompt string, reg *ToolRegistry) (string, error) {
	if strings.TrimSpace(prompt) == "" {
		return "", errors.New("empty prompt")
	}

	contents := []*genai.Content{
		genai.NewContentFromText(prompt, genai.RoleUser),
	}

	config := &genai.GenerateContentConfig{
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{{Text: agentSystemPrompt}},
		},
		Tools: reg.GenaiTools(),
	}

	// Agent loop: let Gemini call tools until it produces a final spoken response
	for range 5 {
		res, err := g.client.Models.GenerateContent(ctx, g.model, contents, config)
		if err != nil {
			return "", err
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
			result := reg.Execute(ctx, fc.Name, fc.Args)
			respParts = append(respParts, genai.NewPartFromFunctionResponse(fc.Name, result))
		}
		contents = append(contents, genai.NewContentFromParts(respParts, genai.RoleUser))
	}

	return "", errors.New("agent exceeded max tool steps")
}
