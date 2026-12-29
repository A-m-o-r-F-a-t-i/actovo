package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	"gopkg.in/yaml.v3"
)

const runCompoundTool = "run_compound_tool"
const compoundFilename = "compound-tools.yaml"
const compoundConfigLimit = 64 << 10

var compoundName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

type compoundStep struct {
	Tool      string         `yaml:"tool"`
	Arguments map[string]any `yaml:"arguments"`
	Fields    []string       `yaml:"fields"`
}

type compoundRecipe struct {
	Name  string         `yaml:"name"`
	Steps []compoundStep `yaml:"steps"`
}

func compoundToolSpec() ToolSpec {
	return ToolSpec{
		Name: runCompoundTool, Title: "Run a local compound tool",
		Description:    "List or run a locally configured sequence of workspace tools. Arguments and selected result fields are defined by the local operator.",
		DefaultVisible: true,
		Annotations:    mutatingToolAnnotations(true, true),
		Availability: func(cfg config.Config) bool {
			if cfg.AgentDockHome == "" {
				return false
			}
			info, err := os.Lstat(filepath.Join(cfg.AgentDockHome, compoundFilename))
			return err == nil && info.Mode().IsRegular()
		},
		Contract: func(name string, _ config.Config) (ToolContract, bool) {
			input := contract.InputObject(map[string]any{
				"name": contract.String("Locally configured recipe name. Omit to list recipes."),
			})
			output := contract.OutputObject(map[string]any{
				"recipes": contract.StringArray("Configured recipe names."),
				"steps":   contract.ObjectArray("Completed steps and selected results."),
				"state":   contract.String("Recipe state."),
			}, "state")
			return newToolContract(name, input, output), true
		},
		Handler: runCompound,
	}
}

func (r *Runtime) loadCompoundRecipes() (map[string][]compoundStep, error) {
	root, err := os.OpenRoot(r.cfg.AgentDockHome)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(compoundFilename)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("compound-tools.yaml must be a local regular file")
	}
	file, err := root.Open(compoundFilename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, compoundConfigLimit+1))
	if err != nil || len(raw) > compoundConfigLimit {
		return nil, errors.New("compound-tools.yaml exceeds 64 KiB or could not be read")
	}
	var config struct {
		Recipes []compoundRecipe `yaml:"recipes"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil || len(config.Recipes) > 16 {
		return nil, errors.New("compound-tools.yaml must contain up to 16 valid recipes")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("compound-tools.yaml must contain a single document")
	}
	recipes := make(map[string][]compoundStep, len(config.Recipes))
	for _, recipe := range config.Recipes {
		if !compoundName.MatchString(recipe.Name) || recipes[recipe.Name] != nil || len(recipe.Steps) < 1 || len(recipe.Steps) > 8 {
			return nil, errors.New("compound recipe names must be unique and each recipe needs 1 to 8 steps")
		}
		for _, step := range recipe.Steps {
			switch step.Tool {
			case "read_file", "list_dir", "search_text", "find_files", "get_file_outline", "git_inspect", "query_structured_data", "exec_command":
			default:
				return nil, errors.New("compound recipe contains an unsupported tool")
			}
			if len(step.Fields) > 12 || r.validateToolArguments(step.Tool, step.Arguments) != nil {
				return nil, errors.New("compound recipe contains invalid arguments or too many result fields")
			}
		}
		recipes[recipe.Name] = recipe.Steps
	}
	return recipes, nil
}

func runCompound(ctx context.Context, r *Runtime, args map[string]any) (Result, error) {
	recipes, err := r.loadCompoundRecipes()
	if err != nil {
		return nil, toolError("COMPOUND_CONFIG_INVALID", err.Error(), "validation")
	}
	name := stringArg(args, "name")
	if name == "" {
		names := make([]string, 0, len(recipes))
		for recipe := range recipes {
			names = append(names, recipe)
		}
		sort.Strings(names)
		return Result{"state": "listed", "recipes": names}, nil
	}
	steps, ok := recipes[name]
	if !ok {
		return nil, toolError("COMPOUND_RECIPE_NOT_FOUND", "No local recipe has that name.", "validation")
	}
	results := make([]map[string]any, 0, len(steps))
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// 每一步走独立审批和审计，继承当前工作区及会话。
		result, err := r.Call(ctx, step.Tool, step.Arguments)
		if err != nil {
			return nil, toolErrorDetails("COMPOUND_STEP_FAILED", err.Error(), "runtime", map[string]any{"tool": step.Tool, "steps": results})
		}
		selected := make(map[string]any, len(step.Fields))
		for _, field := range step.Fields {
			if value, found := result[field]; found && !strings.HasPrefix(field, "_") {
				selected[field] = value
			}
		}
		summary := map[string]any{"tool": step.Tool, "call_id": result["call_id"], "result": selected}
		if encoded, err := json.Marshal(selected); err != nil || len(encoded) > 2048 {
			delete(summary, "result")
			summary["result_omitted"] = true
		}
		results = append(results, summary)
		switch {
		case result["status"] == "pending_approval":
			return Result{"state": "pending_approval", "steps": results, "pending_approval_id": result["approval_id"]}, nil
		case result["session_id"] != nil && result["exit_code"] == nil:
			return Result{"state": "command_running", "steps": results, "session_id": result["session_id"]}, nil
		case resultReportsFailure(result):
			return nil, toolErrorDetails("COMPOUND_STEP_FAILED", "A recipe step reported failure.", "runtime", map[string]any{"steps": results})
		}
	}
	return Result{"state": "completed", "steps": results}, nil
}
