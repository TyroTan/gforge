package core

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v2"
)

// ProductAssetHandler serves GET /assets/products/:product — the lazy-loaded JS bundles.
//
// On first request for a product whose dist file is absent, triggers `npm run build`
// in that product's frontend/ directory (dev convenience). Subsequent requests are
// served with a long-lived cache header (immutable).
//
// In production, all bundles are pre-built at deploy time — the build-on-demand path
// is never taken.
func ProductAssetHandler(rootDir string) fiber.Handler {
	var mu sync.Mutex
	building := map[string]bool{}

	log.Printf("[product-asset] handler registered, rootDir=%q", rootDir)

	return func(c *fiber.Ctx) error {
		name := c.Params("product")
		log.Printf("[product-asset] request: raw param=%q", name)
		name = strings.TrimSuffix(name, ".js")
		if name == "" {
			log.Printf("[product-asset] empty name after trim → 404")
			return fiber.ErrNotFound
		}

		frontendDir := findProductFrontend(rootDir, name)
		log.Printf("[product-asset] name=%q rootDir=%q → frontendDir=%q", name, rootDir, frontendDir)
		if frontendDir == "" {
			log.Printf("[product-asset] product not found in products/ tree → 404")
			return fiber.ErrNotFound
		}

		distPath := filepath.Join(frontendDir, "dist", name+".js")
		_, statErr := os.Stat(distPath)
		log.Printf("[product-asset] distPath=%q exists=%v", distPath, statErr == nil)

		if os.IsNotExist(statErr) {
			mu.Lock()
			if building[name] {
				mu.Unlock()
				log.Printf("[product-asset] build already in progress for %q", name)
				return c.Status(fiber.StatusServiceUnavailable).SendString("build in progress, retry shortly")
			}
			building[name] = true
			mu.Unlock()

			npmPath, _ := exec.LookPath("npm")
			if npmPath == "" {
				npmPath = os.Getenv("HOME") + "/.nvm/versions/node/v24.11.1/bin/npm"
			}
			log.Printf("[product-asset] triggering build: npm=%q dir=%q", npmPath, frontendDir)
			cmd := exec.Command(npmPath, "run", "build")
			cmd.Dir = frontendDir
			cmd.Env = append(os.Environ(), "PATH="+os.Getenv("HOME")+"/.nvm/versions/node/v24.11.1/bin:"+os.Getenv("PATH"))
			out, buildErr := cmd.CombinedOutput()

			mu.Lock()
			delete(building, name)
			mu.Unlock()

			if buildErr != nil {
				log.Printf("[product-asset] build failed for %q: %s", name, string(out))
				return c.Status(fiber.StatusInternalServerError).SendString("build failed: " + string(out))
			}
			log.Printf("[product-asset] build succeeded for %q", name)
		}

		return c.SendFile(distPath)
	}
}

// findProductFrontend walks products/ looking for <group>/<name>/frontend/ and returns
// the frontend directory path. Does NOT require dist to exist yet.
func findProductFrontend(rootDir, name string) string {
	productsDir := filepath.Join(rootDir, "products")
	entries, err := os.ReadDir(productsDir)
	if err != nil {
		log.Printf("[product-asset] findProductFrontend: cannot read productsDir=%q: %v", productsDir, err)
		return ""
	}
	for _, group := range entries {
		if !group.IsDir() {
			continue
		}
		candidate := filepath.Join(productsDir, group.Name(), name, "frontend")
		info, err := os.Stat(candidate)
		log.Printf("[product-asset] checking candidate=%q exists=%v isDir=%v err=%v", candidate, err == nil, err == nil && info.IsDir(), err)
		if err == nil && info.IsDir() {
			return candidate
		}
	}
	return ""
}
