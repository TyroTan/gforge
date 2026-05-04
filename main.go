package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/tyrohunt/axon/server"
)

func main() {
	// Default experiments dir = directory of the binary (i.e. .experiments/ itself).
	experimentsDir := os.Getenv("AXON_DIR")
	if experimentsDir == "" {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		experimentsDir = filepath.Dir(exe)
	}

	// DistDir: built React app served as SPA in production.
	// Set to "" to disable (dev mode: Vite dev server handles the UI).
	distDir := os.Getenv("AXON_DIST_DIR")
	if distDir == "" {
		distDir = filepath.Join(experimentsDir, "web", "dist")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "3456"
	}

	contextTokenLimit := 50_000
	if v := os.Getenv("AXON_CONTEXT_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			contextTokenLimit = n
		}
	}

	softTokenLimit := 250_000
	if v := os.Getenv("AXON_SOFT_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			softTokenLimit = n
		}
	}

	hardTokenLimit := 300_000
	if v := os.Getenv("AXON_HARD_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			hardTokenLimit = n
		}
	}

	questionTarget := 0 // 0 → handler uses defaultQuestionTarget (8)
	if v := os.Getenv("AXON_QUESTION_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			questionTarget = n
		}
	}

	// CLAUDE_CLI_PATH: absolute path to the claude binary.
	// Needed when claude is installed via nvm/npm and not on PATH in non-interactive
	// shells (systemd units, Docker). Resolution: env var → exec.LookPath fallback.
	// Only used when ANTHROPIC_API_KEY is not set (claudecli is the LLM backend).
	claudeCLIPath := os.Getenv("CLAUDE_CLI_PATH")
	if claudeCLIPath == "" {
		if found, err := exec.LookPath("claude"); err == nil {
			claudeCLIPath = found
		}
	}

	// DUMMY_ROLE_MODE gates template/A2A execution. "developer" enables queue routes.
	// Replace with real JWT RBAC before any multi-user deployment.
	dummyRoleMode := os.Getenv("DUMMY_ROLE_MODE")
	if dummyRoleMode == "" {
		dummyRoleMode = "normal"
	}

	// AXON_MAX_TENANTS: 0 (default) = dev mode, no worktrees. N > 0 = enable
	// per-user git worktree isolation with a hard limit of N tenants.
	maxTenants := 0
	if v := os.Getenv("AXON_MAX_TENANTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxTenants = n
		}
	}

	app := server.New(server.Config{
		ExperimentsDir:    experimentsDir,
		DistDir:           distDir,
		Port:              port,
		AnthropicAPIKey:   os.Getenv("ANTHROPIC_API_KEY"),
		ClaudeCLIPath:     claudeCLIPath,
		DummyRoleMode:     dummyRoleMode,
		MaxTenants:        maxTenants,
		ContextTokenLimit: contextTokenLimit,
		SoftTokenLimit:    softTokenLimit,
		HardTokenLimit:    hardTokenLimit,
		QuestionTarget:    questionTarget,
	})

	log.Printf("Axon API on http://localhost:%s  |  UI on http://localhost:5173 (dev)", port)
	log.Fatal(app.Listen(":" + port))
}
