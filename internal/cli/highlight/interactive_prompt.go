package highlight

import "regexp"

// HasInteractivePromptPrefix recognizes prompts that must be emitted raw,
// without adding a shell timestamp. It is a local presentation heuristic, not
// evidence of boot state or permission to send input. Both presentation layers
// share this predicate so neither withholds a recognized interactive line.
func HasInteractivePromptPrefix(line []byte) bool {
	return hasInteractivePrompt(line, false)
}

func hasInteractivePrompt(line []byte, bounded bool) bool {
	for _, pattern := range interactivePromptPatterns {
		if prefix := pattern.Find(line); prefix != nil && confirmedPromptEnd(line, len(prefix), bounded) {
			return true
		}
	}
	return false
}

var interactivePromptPatterns = []*regexp.Regexp{
	bootloaderPromptPattern,
	// Minimal POSIX primary prompts and the secondary continuation prompt.
	regexp.MustCompile(`^[$#>](?:[ \t]+|$)`),
	// U-Boot variants.
	regexp.MustCompile(`^(?:=>|(?:[A-Za-z0-9_.-]+[ \t]+)*U-Boot[ \t]*>|Zynq(?:MP)?[ \t]*>)`),
	// barebox.
	regexp.MustCompile(defaults.Prompts["timestampExcludedPattern"]),
	// GRUB rescue.
	regexp.MustCompile(`^grub[ \t]+rescue>`),
	// UEFI filesystem shell.
	regexp.MustCompile(`(?i)^fs[0-9]+:\\[^>\r\n]*>`),
	// Cisco ROMMON.
	regexp.MustCompile(`^(?:[A-Za-z0-9_.-]+[ \t]+)?rommon[ \t]+(?:[0-9]+[ \t]*)?>`),
	// Zephyr.
	regexp.MustCompile(`^(?:uart|rtt|usb):[^ \t\r\n]*[$#](?:[ \t]+|$)`),
	// RT-Thread.
	regexp.MustCompile(`^(?:msh|finsh)[ \t]+[^>\r\n]*>`),
	// MicroPython REPL.
	regexp.MustCompile(`^(?:>>>|\.\.\.|===)(?:[ \t]+|$)`),
	// Remote login.
	regexp.MustCompile(`(?i)^(?:(?:[A-Za-z0-9_.-]+[ \t]+)?login:|password:)(?:[ \t]+|$)`),
	// initramfs recovery.
	regexp.MustCompile(`^\(initramfs\)`),
	// Interactive GDB.
	regexp.MustCompile(`^\(gdb\)`),
}

// ProbeTimestampPrompt classifies visible prompt text for timestamp presentation.
// Interactive prompts are forwarded raw. At the probe limit a match ending at
// the edge needs a real delimiter before it can consume the candidate.
func ProbeTimestampPrompt(line []byte, atLimit bool) (interactive, stamp bool) {
	if hasInteractivePrompt(line, atLimit) {
		return true, false
	}
	prefix := timestampPromptPattern.Find(line)
	return false, prefix != nil && confirmedPromptEnd(line, len(prefix), atLimit)
}

var timestampPromptPattern = regexp.MustCompile(defaults.Prompts["timestampPromptPattern"])
