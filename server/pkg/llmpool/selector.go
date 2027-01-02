package llmpool

import (
	"fmt"
	"sort"
	"strings"
)

type scoredCandidate struct {
	cand     Candidate
	cooldown bool
}

// selectCandidate finds the best server for req across the fallback chain.
// When ignoreCapacity is true (read-only capability checks), live load,
// cooldown, health flags and exclusion lists are ignored so callers can tell
// permanent model/capability mismatches apart from temporary saturation.
// Caller must hold p.mu.
func (p *Pool) selectCandidate(snap *Snapshot, req RouteRequest, exclude map[uint64]bool, ignoreCapacity bool) (Candidate, bool, error) {
	chain := modelFallbackChain(snap, req.Model)
	if len(chain) == 0 {
		return Candidate{}, false, fmt.Errorf("%w: %s", ErrModelNotInPool, req.Model)
	}

	var (
		lastCapErr error
		sawModel   bool
		sawHealthy bool
	)

	for hop, modelName := range chain {
		var cands []scoredCandidate
		var capReason string

		for _, s := range snap.Servers {
			if !s.Enabled {
				continue
			}
			rt := p.runtime[s.ID]
			hasModel := false
			for _, m := range s.Models {
				if strings.EqualFold(m.Name, modelName) {
					hasModel = true
					break
				}
			}
			if hasModel {
				sawModel = true
				if rt == nil || rt.health != HealthUnhealthy {
					sawHealthy = true
				}
			}
			if !ignoreCapacity {
				if exclude[s.ID] {
					continue
				}
				if rt != nil && rt.health == HealthUnhealthy {
					continue
				}
				if rt != nil && s.MaxInFlight > 0 && rt.inFlight >= s.MaxInFlight {
					continue
				}
			}
			if s.MaxPromptBytes > 0 && req.PromptBytes > s.MaxPromptBytes {
				continue
			}

			for _, m := range s.Models {
				if !strings.EqualFold(m.Name, modelName) {
					continue
				}
				sawModel = true
				if rt == nil || rt.health != HealthUnhealthy {
					sawHealthy = true
				}
				if !m.Enabled {
					continue
				}
				if reason := capabilityMismatch(s, m, req); reason != "" {
					capReason = reason
					continue
				}
				inFlight := 0
				cooling := false
				if rt != nil {
					inFlight = rt.inFlight
					cooling = p.now().Before(rt.cooldownUntil)
				}
				cands = append(cands, scoredCandidate{
					cand: Candidate{
						ServerID:      s.ID,
						ServerHandle:  s.Handle,
						Backend:       s.Backend,
						BaseURL:       s.URL,
						Secret:        s.Secret,
						ModelName:     m.Name,
						NumCtx:        effectiveNumCtx(s, m),
						ContextWindow: m.Capabilities.ContextWindow,
						Priority:      s.Priority,
						InFlight:      inFlight,
					},
					cooldown: cooling,
				})
			}
		}

		if len(cands) > 0 {
			// Prefer servers not in post-failure cooldown; if all are cooling
			// down, they still serve as a last resort.
			hasFresh := false
			for _, c := range cands {
				if !c.cooldown {
					hasFresh = true
					break
				}
			}
			filtered := cands[:0]
			for _, c := range cands {
				if hasFresh && c.cooldown {
					continue
				}
				filtered = append(filtered, c)
			}

			n := len(filtered)
			if n > 1 {
				shift := int(p.rr % uint64(n))
				rotated := make([]scoredCandidate, 0, n)
				rotated = append(rotated, filtered[shift:]...)
				rotated = append(rotated, filtered[:shift]...)
				filtered = rotated
			}
			sort.SliceStable(filtered, func(i, j int) bool {
				a, b := filtered[i].cand, filtered[j].cand
				if a.InFlight != b.InFlight {
					return a.InFlight < b.InFlight
				}
				return a.Priority < b.Priority
			})
			return filtered[0].cand, hop > 0, nil
		}

		if capReason != "" {
			lastCapErr = &CapabilityError{Model: modelName, Reason: capReason}
		}
	}

	if lastCapErr != nil {
		return Candidate{}, false, lastCapErr
	}
	if sawModel {
		if !sawHealthy {
			return Candidate{}, false, fmt.Errorf("%w: all servers hosting %q are unhealthy", ErrNoHealthyServer, req.Model)
		}
		return Candidate{}, false, fmt.Errorf("%w: all servers hosting %q are at capacity or excluded", ErrPoolBusy, req.Model)
	}
	return Candidate{}, false, fmt.Errorf("%w: %s", ErrModelNotInPool, req.Model)
}

func capabilityMismatch(s ServerSnapshot, m ModelSnapshot, req RouteRequest) string {
	c := m.Capabilities
	if req.NeedsEmbedding {
		if !c.Embedding {
			return "model does not support embeddings"
		}
		return ""
	}
	if c.Embedding {
		return "embedding model cannot serve chat completions"
	}
	if req.Structured && !c.Structured {
		return "model does not support structured output"
	}
	if req.NeedsTools && !c.Tools {
		return "model does not support native tool calling"
	}
	if req.NeedsVision && !c.Vision {
		return "model does not support vision input"
	}
	if req.PromptBytes > 0 {
		win := m.Capabilities.ContextWindow
		if s.NumCtx > 0 && (win == 0 || s.NumCtx < win) {
			win = s.NumCtx
		}
		if win > 0 {
			// Rough token estimate for JSON/Cyrillic prompts (~4 bytes/token on
			// qwen BPE). Kept intentionally optimistic: borderline prompts are
			// sent to Ollama, which authoritatively reports context overflow.
			estTokens := (req.PromptBytes + 3) / 4
			if estTokens+req.MaxTokens > win {
				return fmt.Sprintf("estimated prompt+output (%d tokens) exceeds context window (%d)", estTokens+req.MaxTokens, win)
			}
		}
	}
	return ""
}

func effectiveNumCtx(s ServerSnapshot, m ModelSnapshot) int {
	if s.NumCtx > 0 {
		return s.NumCtx
	}
	return 0
}

// modelFallbackChain resolves req.Model and walks FallbackModel links on the
// models carrying it, guarding against cycles and limiting depth.
func modelFallbackChain(snap *Snapshot, want string) []string {
	if strings.TrimSpace(want) == "" {
		return nil
	}
	visited := map[string]bool{strings.ToLower(want): true}
	chain := []string{want}

	current := want
	for len(chain) < MaxFallbackHops {
		next := ""
		for _, s := range snap.Servers {
			if !s.Enabled {
				continue
			}
			for _, m := range s.Models {
				if strings.EqualFold(m.Name, current) && strings.TrimSpace(m.FallbackModel) != "" {
					next = strings.TrimSpace(m.FallbackModel)
					break
				}
			}
			if next != "" {
				break
			}
		}
		if next == "" || visited[strings.ToLower(next)] {
			break
		}
		visited[strings.ToLower(next)] = true
		chain = append(chain, next)
		current = next
	}
	return chain
}
