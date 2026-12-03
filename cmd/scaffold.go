package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/gavindsouza/weg/internal/output"
)

var scaffoldForce bool

func scaffoldAI(projectPath string) error {
	output.Print("Scaffolding AI agent configuration...")

	// Create CLAUDE.md
	claudePath := filepath.Join(projectPath, "CLAUDE.md")
	if err := writeFileIfNotExists(claudePath, tmpl("claude.md")); err != nil {
		return err
	}
	output.Printf("  Created %s", claudePath)

	// Create .claude/commands directory
	commandsDir := filepath.Join(projectPath, ".claude", "commands")
	if err := os.MkdirAll(commandsDir, 0755); err != nil {
		return fmt.Errorf("failed to create commands directory: %w", err)
	}

	// Create frappe.review skill
	reviewPath := filepath.Join(commandsDir, "frappe.review.md")
	if err := writeFileIfNotExists(reviewPath, tmpl("frappe-review.md")); err != nil {
		return err
	}
	output.Printf("  Created %s", reviewPath)

	output.Print("AI agent configuration complete!")
	return nil
}

func scaffoldPrecommit(projectPath string) error {
	output.Print("Scaffolding pre-commit configuration...")

	configPath := filepath.Join(projectPath, ".pre-commit-config.yaml")
	if err := writeFileIfNotExists(configPath, tmpl("scaffold-precommit.yaml")); err != nil {
		return err
	}
	output.Printf("  Created %s", configPath)

	output.Print("\nPre-commit configuration complete!")
	output.Print("Run these commands to activate:")
	output.Print("  pip install pre-commit")
	output.Print("  pre-commit install")
	return nil
}

func writeFileIfNotExists(path, content string) error {
	if !scaffoldForce {
		if _, err := os.Stat(path); err == nil {
			output.Printf("  Skipping %s (already exists, use --force to overwrite)", path)
			return nil
		}
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	return os.WriteFile(path, []byte(content), 0644)
}
