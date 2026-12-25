package ai

import (
	"context"
	"deskai/audio"
	"deskai/protocol"
	"log"
	"strings"
)

type TurnResult struct {
	Mood       uint8
	Reply      string
	Audio      []byte
	NewVolume  *int
	MusicTrack string
}

type Pipeline struct {
	stt      STTProvider
	llm      *GeminiClient
	tts      TTSProvider
	registry *ToolRegistry
	volume   int
	turn     TurnState
}

func NewPipeline(stt STTProvider, llm *GeminiClient, tts TTSProvider) *Pipeline {
	p := &Pipeline{
		stt:      stt,
		llm:      llm,
		tts:      tts,
		registry: NewToolRegistry(),
		volume:   80,
	}
	RegisterDefaultTools(
		p.registry,
		func() int { return p.volume },
		func(v int) { p.volume = v },
		&p.turn,
	)
	return p
}

// RegisterTool lets you plug in extra custom tools from anywhere (e.g. main.go).
func (p *Pipeline) RegisterTool(t Tool) {
	p.registry.Register(t)
}

func (p *Pipeline) ProcessUtterance(ctx context.Context, pcm []byte) (TurnResult, error) {
	var out TurnResult
	if len(pcm) == 0 {
		return out, nil
	}
	raw := audio.WrapWAV(pcm)

	text, err := p.stt.Transcribe(ctx, raw)
	if err != nil {
		return out, err
	}
	cleanIn := strings.TrimSpace(text)
	if strings.HasPrefix(cleanIn, "[") || strings.HasPrefix(cleanIn, "(") {
		return out, nil
	}
	if cleanIn == "" || cleanIn == "0:00" || cleanIn == "00:00" {
		return out, nil
	}
	log.Printf("User: %s\n", cleanIn)

	p.turn = TurnState{} // reset per-turn side effects
	reply, err := p.llm.Reply(ctx, cleanIn, p.registry)
	if err != nil {
		return out, err
	}
	log.Printf("AI: %s\n", reply)

	mood, cleanReply := parseMood(reply)
	var synth []byte
	if cleanReply != "" {
		synth, err = p.tts.Synthesize(ctx, cleanReply)
		if err != nil {
			return out, err
		}
	}

	return TurnResult{
		Mood:       mood,
		Reply:      cleanReply,
		Audio:      synth,
		NewVolume:  p.turn.NewVolume,
		MusicTrack: p.turn.MusicTrack,
	}, nil
}

func parseMood(raw string) (uint8, string) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end > 0 && end < 15 {
			tag := strings.ToUpper(s[:end+1])
			clean := strings.TrimSpace(s[end+1:])
			switch tag {
			case "[ANNOYED]":
				return protocol.MoodAnnoyed, clean
			case "[HAPPY]":
				return protocol.MoodHappy, clean
			case "[LAUGH]":
				return protocol.MoodLaugh, clean
			case "[ANGRY]":
				return protocol.MoodAngry, clean
			case "[SAD]":
				return protocol.MoodSad, clean
			case "[COOL]":
				return protocol.MoodCool, clean
			default:
				return protocol.MoodNormal, clean
			}
		}
	}
	return protocol.MoodNormal, s
}
