package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/tyrohunt/axon/products/axon_group/axon_v3/server"
)

func main() {
	experimentsDir := os.Getenv("AXON_DIR")
	if experimentsDir == "" {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		experimentsDir = filepath.Dir(exe)
	}

	distDir := os.Getenv("AXON_DIST_DIR")
	if distDir == "" {
		distDir = filepath.Join(experimentsDir, "web", "dist")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "3459"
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
	questionTarget := 0
	if v := os.Getenv("AXON_QUESTION_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			questionTarget = n
		}
	}

	claudeCLIPath := os.Getenv("CLAUDE_CLI_PATH")
	if claudeCLIPath == "" {
		if found, err := exec.LookPath("claude"); err == nil {
			claudeCLIPath = found
		}
	}

	dummyRoleMode := os.Getenv("DUMMY_ROLE_MODE")
	if dummyRoleMode == "" {
		dummyRoleMode = "normal"
	}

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

	log.Printf("axon_v3 API on http://localhost:%s", port)
	log.Fatal(app.Listen(":" + port))
}
