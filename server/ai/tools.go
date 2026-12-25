package ai

import (
	"context"
	"log"
	"math/rand"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/genai"
)

type ToolFunc func(ctx context.Context, args map[string]any) (map[string]any, error)

type Tool struct {
	Decl *genai.FunctionDeclaration
	Run  ToolFunc
}

type ToolRegistry struct {
	tools map[string]Tool
	order []string
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]Tool),
	}
}

func (r *ToolRegistry) Register(t Tool) {
	name := t.Decl.Name
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = t
}

func (r *ToolRegistry) GenaiTools() []*genai.Tool {
	if len(r.order) == 0 {
		return nil
	}
	decls := make([]*genai.FunctionDeclaration, 0, len(r.order))
	for _, name := range r.order {
		decls = append(decls, r.tools[name].Decl)
	}
	return []*genai.Tool{{FunctionDeclarations: decls}}
}

func (r *ToolRegistry) Execute(ctx context.Context, name string, args map[string]any) map[string]any {
	tool, ok := r.tools[name]
	if !ok {
		return map[string]any{"error": "unknown tool: " + name}
	}
	res, err := tool.Run(ctx, args)
	if err != nil {
		log.Printf("[Tool] %s error: %v\n", name, err)
		return map[string]any{"error": err.Error()}
	}
	return res
}

// TurnState holds side-effects requested by tools during a single user turn.
type TurnState struct {
	NewVolume  *int
	MusicTrack string
}

// RegisterDefaultTools wires all built-in DeskAI capabilities into the registry.
func RegisterDefaultTools(r *ToolRegistry, getVol func() int, setVol func(int), turn *TurnState) {
	// 1. Server Vitals (CPU, Temp, RAM, Disk)
	r.Register(Tool{
		Decl: &genai.FunctionDeclaration{
			Name:        "get_server_vitals",
			Description: "Get live Linux server CPU load, temperature, RAM usage, and disk space.",
			Parameters: &genai.Schema{
				Type:       genai.TypeObject,
				Properties: map[string]*genai.Schema{},
			},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			return map[string]any{"vitals": getSystemVitals()}, nil
		},
	})

	// 2. Get Current Speaker Volume
	r.Register(Tool{
		Decl: &genai.FunctionDeclaration{
			Name:        "get_volume",
			Description: "Get the current speaker volume percentage (0 to 100).",
			Parameters: &genai.Schema{
				Type:       genai.TypeObject,
				Properties: map[string]*genai.Schema{},
			},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			return map[string]any{"volume_percent": getVol()}, nil
		},
	})

	// 3. Set Speaker Volume
	r.Register(Tool{
		Decl: &genai.FunctionDeclaration{
			Name:        "set_volume",
			Description: "Set speaker volume percentage (0 to 100). If user asks for a relative change like louder or quieter, call get_volume first.",
			Parameters: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"percent": {
						Type:        genai.TypeInteger,
						Description: "Target volume from 0 (mute) to 100 (max).",
					},
				},
				Required: []string{"percent"},
			},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			v, ok := argInt(args, "percent")
			if !ok {
				return map[string]any{"error": "missing integer percent"}, nil
			}
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
			setVol(v)
			turn.NewVolume = &v
			return map[string]any{"volume_percent": v, "status": "updated"}, nil
		},
	})

	// 4. List Local Music Library
	r.Register(Tool{
		Decl: &genai.FunctionDeclaration{
			Name:        "list_music_tracks",
			Description: "List all available music files in the local library so you can pick one to match a user's request or vibe.",
			Parameters: &genai.Schema{
				Type:       genai.TypeObject,
				Properties: map[string]*genai.Schema{},
			},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			tracks := GetAvailableTracks("music")
			return map[string]any{"tracks": tracks, "count": len(tracks)}, nil
		},
	})

	// 5. Queue a Music Track to Stream After Replying
	r.Register(Tool{
		Decl: &genai.FunctionDeclaration{
			Name:        "play_music",
			Description: "Queue a music track from the library to stream after your spoken reply. Pass an exact path from list_music_tracks, a keyword/artist, or leave empty for a random song.",
			Parameters: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"track": {
						Type:        genai.TypeString,
						Description: "Track path or search keyword (e.g. 'LinkinPark/06. In the End.flac' or 'Metallica'). Empty picks random.",
					},
				},
			},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			query := argString(args, "track")
			chosen := findTrack("music", query)
			if chosen == "" {
				return map[string]any{"error": "no matching music tracks found in music/ folder"}, nil
			}
			turn.MusicTrack = chosen
			return map[string]any{"queued_track": chosen}, nil
		},
	})

	// 6. Server System Actions
	r.Register(Tool{
		Decl: &genai.FunctionDeclaration{
			Name:        "run_server_action",
			Description: "Execute a system maintenance action on the host server.",
			Parameters: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"action": {
						Type:        genai.TypeString,
						Description: "Action to execute.",
						Enum:        []string{"reboot", "suspend", "docker_restart"},
					},
				},
				Required: []string{"action"},
			},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			action := argString(args, "action")
			log.Printf("[CMD] Scheduling server action: %s\n", action)

			switch action {
			case "reboot":
				go func() {
					time.Sleep(4 * time.Second)
					if out, err := exec.Command("systemctl", "reboot").CombinedOutput(); err != nil {
						log.Printf("[CMD] reboot failed: %v (%s)\n", err, string(out))
					}
				}()
			case "suspend":
				go func() {
					time.Sleep(4 * time.Second)
					_ = exec.Command("systemctl", "suspend").Run()
				}()
			case "docker_restart":
				go func() {
					_ = exec.Command("sudo", "systemctl", "restart", "docker").Run()
				}()
			default:
				return map[string]any{"error": "unauthorized action: " + action}, nil
			}
			return map[string]any{"status": "scheduled", "action": action}, nil
		},
	})

	// =========================================================================
	// ADD YOUR OWN CUSTOM TOOLS BELOW!
	// Just copy a r.Register(Tool{ ... }) block. Nothing else to edit!
	// =========================================================================
}

func findTrack(dir, query string) string {
	tracks := GetAvailableTracks(dir)
	if len(tracks) == 0 {
		return ""
	}
	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return filepath.Join(dir, tracks[rand.Intn(len(tracks))])
	}
	for _, t := range tracks {
		if strings.ToLower(t) == q {
			return filepath.Join(dir, t)
		}
	}
	for _, t := range tracks {
		if strings.Contains(strings.ToLower(t), q) {
			return filepath.Join(dir, t)
		}
	}
	return filepath.Join(dir, tracks[rand.Intn(len(tracks))])
}

func argString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func argInt(args map[string]any, key string) (int, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}
