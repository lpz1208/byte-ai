package pipeline

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/super-individual/backend/internal/eino"
	"github.com/super-individual/backend/internal/workspace"
)

// FileSpec describes a file to be generated in parallel.
type FileSpec struct {
	Path        string
	Description string
	Content     string // optional: existing content for context
	ChangeType  string // "modify" or "add"
}

// parallelWorkerResult holds the result of a single worker's generation.
type parallelWorkerResult struct {
	Path    string
	Content string
	Error   error
}

// GenerateInParallel generates multiple files in parallel using a worker pool.
// It follows a three-phase flow:
//  1. LLM generates interface specs (function signatures, types) shared across workers
//  2. Worker pool generates individual files in parallel, each with the shared interface spec
//  3. Results are merged into a single map
//
// Auto-skips parallel generation when file count <= 1.
func GenerateInParallel(ctx context.Context, chatModel *eino.GLMChatModel, ws *workspace.Workspace, files []FileSpec, maxWorkers int) (map[string]string, error) {
	if len(files) == 0 {
		return make(map[string]string), nil
	}

	// Auto-skip: single file or fewer
	if len(files) <= 1 {
		result, err := generateSingle(ctx, chatModel, files[0])
		if err != nil {
			return nil, err
		}
		return map[string]string{files[0].Path: result}, nil
	}

	// Cap workers
	if maxWorkers <= 0 {
		maxWorkers = 3
	}
	if maxWorkers > len(files) {
		maxWorkers = len(files)
	}

	// Phase 1: Generate shared interface specs
	interfaceSpec, err := generateInterfaceSpecs(ctx, chatModel, ws, files)
	if err != nil {
		// Fall back to sequential generation without shared specs
		return generateSequential(ctx, chatModel, files)
	}

	// Phase 2: Worker pool for parallel generation
	results := make(chan parallelWorkerResult, len(files))
	jobs := make(chan FileSpec, len(files))

	var wg sync.WaitGroup

	// Start workers
	for w := 0; w < maxWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for spec := range jobs {
				select {
				case <-ctx.Done():
					results <- parallelWorkerResult{Path: spec.Path, Error: ctx.Err()}
					return
				default:
				}

				content, err := generateFileWithSpec(ctx, chatModel, spec, interfaceSpec)
				results <- parallelWorkerResult{Path: spec.Path, Content: content, Error: err}
			}
		}()
	}

	// Send jobs
	for _, f := range files {
		jobs <- f
	}
	close(jobs)

	// Wait for completion in a separate goroutine
	go func() {
		wg.Wait()
		close(results)
	}()

	// Phase 3: Merge results
	output := make(map[string]string, len(files))
	for result := range results {
		if result.Error != nil {
			output[result.Path] = fmt.Sprintf("ERROR: %v", result.Error)
			continue
		}
		output[result.Path] = result.Content
	}

	return output, nil
}

// generateInterfaceSpecs calls the LLM once to generate shared interface specs
// that all workers can reference for consistency.
func generateInterfaceSpecs(ctx context.Context, chatModel *eino.GLMChatModel, ws *workspace.Workspace, files []FileSpec) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	default:
	}

	var sb strings.Builder
	sb.WriteString("We are implementing the following files in parallel. ")
	sb.WriteString("Generate shared interface specifications (function signatures, types, constants) that ensure consistency across all files.\n\n")

	for _, f := range files {
		sb.WriteString(fmt.Sprintf("### %s (%s)\n%s\n\n", f.Path, f.ChangeType, f.Description))
		if f.Content != "" {
			sb.WriteString(fmt.Sprintf("Current content:\n```\n%s\n```\n\n", TruncateString(f.Content, 2000)))
		}
	}

	// Add workspace context if available
	if ws != nil {
		if ft, err := ws.FileTree(); err == nil && ft != "" {
			sb.WriteString("## Project Structure\n```\n")
			sb.WriteString(TruncateString(ft, 3000))
			sb.WriteString("\n```\n")
		}
	}

	systemPrompt := "You are a senior architect. Generate concise interface specifications (Go or TypeScript interfaces, function signatures, shared types) for the described files. Output only the specifications, no implementations."
	prompt := sb.String()

	specs, err := chatModel.Chat(ctx, systemPrompt, prompt)
	if err != nil {
		return "", fmt.Errorf("generate interface specs: %w", err)
	}

	return specs, nil
}

// generateFileWithSpec generates a single file using the shared interface specs.
func generateFileWithSpec(ctx context.Context, chatModel *eino.GLMChatModel, spec FileSpec, interfaceSpec string) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	default:
	}

	systemPrompt := "You are an expert developer. Generate the COMPLETE file content. Output ONLY the file content, no explanations or markdown fences."

	var prompt strings.Builder
	prompt.WriteString(fmt.Sprintf("Generate the file `%s`.\n\n", spec.Path))
	prompt.WriteString(fmt.Sprintf("Description: %s\n\n", spec.Description))

	if spec.ChangeType == "modify" && spec.Content != "" {
		prompt.WriteString("### Original Content\n```\n")
		prompt.WriteString(TruncateString(spec.Content, 4000))
		prompt.WriteString("\n```\n\n")
		prompt.WriteString("Modify the original content as described.\n\n")
	}

	if interfaceSpec != "" {
		prompt.WriteString("### Shared Interface Specifications\n")
		prompt.WriteString(TruncateString(interfaceSpec, 3000))
		prompt.WriteString("\n\n")
	}

	prompt.WriteString("Output the complete file content now.")

	result, err := chatModel.Chat(ctx, systemPrompt, prompt.String())
	if err != nil {
		return "", err
	}

	// Clean up: remove markdown fences if present
	result = strings.TrimPrefix(result, "```")
	// Remove language identifier on first line
	if idx := strings.Index(result, "\n"); idx >= 0 && !strings.Contains(result[:idx], " ") {
		result = result[idx+1:]
	}
	result = strings.TrimSuffix(result, "```")
	result = strings.TrimSpace(result)

	return result, nil
}

// generateSingle generates a single file (no parallelism needed).
func generateSingle(ctx context.Context, chatModel *eino.GLMChatModel, spec FileSpec) (string, error) {
	return generateFileWithSpec(ctx, chatModel, spec, "")
}

// generateSequential generates files one by one as a fallback.
func generateSequential(ctx context.Context, chatModel *eino.GLMChatModel, files []FileSpec) (map[string]string, error) {
	output := make(map[string]string, len(files))
	for _, spec := range files {
		select {
		case <-ctx.Done():
			return output, ctx.Err()
		default:
		}
		content, err := generateFileWithSpec(ctx, chatModel, spec, "")
		if err != nil {
			output[spec.Path] = fmt.Sprintf("ERROR: %v", err)
			continue
		}
		output[spec.Path] = content
	}
	return output, nil
}
