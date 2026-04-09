// Package wizard implements the interactive neo init setup wizard.
package wizard

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Prompter handles interactive stdin/stdout prompts.
type Prompter struct {
	scanner *bufio.Scanner
	out     io.Writer
}

// NewPrompter creates a prompter on stdin/stdout.
func NewPrompter() *Prompter {
	return &Prompter{
		scanner: bufio.NewScanner(os.Stdin),
		out:     os.Stdout,
	}
}

// Confirm shows a pre-filled value. Enter accepts, typing replaces, "s" or empty skips if no default.
// Returns the final value and whether it was skipped.
func (p *Prompter) Confirm(label, prefilled string) (string, bool) {
	if prefilled != "" {
		fmt.Fprintf(p.out, "  %s [%s]: ", label, prefilled)
	} else {
		fmt.Fprintf(p.out, "  %s: ", label)
	}

	if !p.scanner.Scan() {
		return prefilled, prefilled == ""
	}

	input := strings.TrimSpace(p.scanner.Text())

	if input == "" {
		return prefilled, prefilled == ""
	}
	if input == "s" || input == "skip" {
		return "", true
	}
	return input, false
}

// Choose presents numbered options. Returns the selected index.
func (p *Prompter) Choose(label string, options []string, defaultIdx int) int {
	fmt.Fprintf(p.out, "  %s:\n", label)
	for i, opt := range options {
		marker := "  "
		if i == defaultIdx {
			marker = "→ "
		}
		fmt.Fprintf(p.out, "    %s%d. %s\n", marker, i+1, opt)
	}
	fmt.Fprintf(p.out, "  Choice [%d]: ", defaultIdx+1)

	if !p.scanner.Scan() {
		return defaultIdx
	}

	input := strings.TrimSpace(p.scanner.Text())
	if input == "" {
		return defaultIdx
	}

	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(options) {
		return defaultIdx
	}
	return n - 1
}

// AskYN asks a yes/no question with a default.
func (p *Prompter) AskYN(label string, defaultYes bool) bool {
	hint := "y/N"
	if defaultYes {
		hint = "Y/n"
	}
	fmt.Fprintf(p.out, "  %s [%s]: ", label, hint)

	if !p.scanner.Scan() {
		return defaultYes
	}

	input := strings.TrimSpace(strings.ToLower(p.scanner.Text()))
	if input == "" {
		return defaultYes
	}
	return input == "y" || input == "yes"
}

// Secret prompts for a sensitive value. Shows which env var to use instead.
func (p *Prompter) Secret(label, envVarName string) string {
	fmt.Fprintf(p.out, "  %s (or set %s later): ", label, envVarName)

	if !p.scanner.Scan() {
		return ""
	}

	input := strings.TrimSpace(p.scanner.Text())
	if input == "" {
		return "${" + envVarName + "}"
	}
	return input
}

// MultiSelect presents options with checkboxes. User types numbers to toggle.
// Returns indices of selected options.
func (p *Prompter) MultiSelect(label string, options []string, preSelected []int) []int {
	selected := make(map[int]bool)
	for _, i := range preSelected {
		selected[i] = true
	}

	fmt.Fprintf(p.out, "  %s (type numbers to toggle, Enter when done):\n", label)
	for i, opt := range options {
		check := "[ ]"
		if selected[i] {
			check = "[✓]"
		}
		fmt.Fprintf(p.out, "    %d. %s %s\n", i+1, check, opt)
	}
	fmt.Fprintf(p.out, "  Toggle: ")

	if !p.scanner.Scan() {
		return preSelected
	}

	input := strings.TrimSpace(p.scanner.Text())
	if input == "" {
		// Return current selection
		var result []int
		for i := range options {
			if selected[i] {
				result = append(result, i)
			}
		}
		return result
	}

	// Parse comma-separated or space-separated numbers
	for _, tok := range strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.Atoi(strings.TrimSpace(tok))
		if err == nil && n >= 1 && n <= len(options) {
			idx := n - 1
			selected[idx] = !selected[idx]
		}
	}

	var result []int
	for i := range options {
		if selected[i] {
			result = append(result, i)
		}
	}
	return result
}

// Section prints a section header.
func (p *Prompter) Section(title string) {
	fmt.Fprintf(p.out, "\n%s\n", strings.ToUpper(title))
}

// Info prints an info line.
func (p *Prompter) Info(format string, args ...interface{}) {
	fmt.Fprintf(p.out, "  "+format+"\n", args...)
}

// Separator prints a visual divider.
func (p *Prompter) Separator() {
	fmt.Fprintln(p.out, strings.Repeat("─", 50))
}
