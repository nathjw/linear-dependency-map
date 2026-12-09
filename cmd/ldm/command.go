package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func (a application) run(ctx context.Context, args []string) error {
	// Cobra's completion diagnostics include raw arguments and bypass its error
	// writer. Reject malformed requests before entering that path.
	if index := slices.IndexFunc(args, func(arg string) bool {
		return arg == cobra.ShellCompRequestCmd || arg == cobra.ShellCompNoDescRequestCmd
	}); index >= 0 {
		if index != 0 || !a.validCompletion(args[1:]) {
			_, err := fmt.Fprintf(a.out, ":%d\n", cobra.ShellCompDirectiveError|cobra.ShellCompDirectiveNoFileComp)
			return err
		}
	}
	cmd := a.command()
	// A nil argument slice tells Cobra to read os.Args; callers own the input.
	args = append([]string{}, args...)
	// Keep named values and shell completion compatible with the existing string
	// flag while allowing a bare --fixture to choose the showcase. Never rewrite
	// positional arguments following the end-of-options marker.
	if len(args) > 0 && args[0] == "serve" {
		for i, arg := range args {
			if arg == "--" {
				break
			}
			if arg == "--fixture" && (i+1 == len(args) || strings.HasPrefix(args[i+1], "-")) {
				args[i] = "--fixture=showcase"
			}
		}
	}
	cmd.SetArgs(args)
	return cmd.ExecuteContext(ctx)
}

func (a application) command() *cobra.Command {
	root := &cobra.Command{
		Use:   "ldm",
		Short: "Explore Linear dependencies in your browser",
		Long: `Explore a read-only map of Linear issue dependencies in your browser.

Get started with 'ldm auth set', then run 'ldm serve'.
Try embedded demonstration data without a Linear account using --fixture.`,
		Example: `  ldm auth set
  ldm serve
  ldm serve --fixture --no-open
  ldm serve --fixture reference --no-open`,
		Args:              commandArgs,
		RunE:              showHelp,
		SilenceErrors:     true,
		SilenceUsage:      true,
		ValidArgsFunction: cobra.NoFileCompletions,
	}
	root.SetOut(a.out)
	root.SetErr(io.Discard) // main prints errors once; completion needs only stdout.
	root.SetFlagErrorFunc(flagError)

	auth := &cobra.Command{
		Use:   "auth",
		Short: "Manage your saved Linear API key",
		Long: `Manage the encrypted Linear API key saved on this computer.

Enter keys only at the hidden terminal prompt, never as arguments.
Restart any running ldm server after changing or clearing the credential.
Clearing a local credential does not revoke the key in Linear.`,
		Example: "  ldm auth set\n  ldm auth clear",
		Args:    commandArgs, RunE: showHelp, ValidArgsFunction: cobra.NoFileCompletions,
	}
	auth.AddCommand(&cobra.Command{
		Use:   "set",
		Short: "Save or replace a key using a hidden terminal prompt",
		Long: `Enter a Linear personal API key with Read permission at the hidden prompt.
The key is validated before it replaces your saved credential, then encrypted
using the OS keyring. A failed validation keeps your existing credential.

Restart any running ldm server to use the new credential.`,
		Example: "  ldm auth set",
		Args:    commandArgs, ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.auth(cmd.Context(), false) },
	}, &cobra.Command{
		Use:   "clear",
		Short: "Remove the local credential without revoking the key in Linear",
		Long: `Remove the saved credential from this computer.
This does not revoke the key in Linear. Restart any running ldm server for
this change to take effect. To revoke the key, use your Linear settings.`,
		Example: "  ldm auth clear",
		Args:    commandArgs, ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.auth(cmd.Context(), true) },
	})

	var fixture string
	var port int
	var noOpen bool
	serve := &cobra.Command{
		Use:   "serve",
		Short: "Start the local map and open it in your browser",
		Long: `Start the map at http://127.0.0.1:8787 using your saved Linear credential.
Choose a team, project and milestones in the browser. Press Ctrl-C to stop.

Use --fixture for the realistic showcase, or --fixture NAME for a specific
example, without credentials or a network connection. Live connection failures
never fall back to demonstration data.

Available fixtures: ` + strings.Join(fixtures.Names(), ", "),
		Example: `  ldm serve
  ldm serve --port 8788
  ldm serve --port 0 --no-open
  ldm serve --fixture --no-open
  ldm serve --fixture reference --no-open`,
		Args: commandArgs, ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if port < 0 || port > 65535 {
				return usageError(cmd, "--port must be between 0 and 65535 (0 chooses an available port)")
			}
			if cmd.Flags().Changed("fixture") && !slices.Contains(fixtures.Names(), fixture) {
				return usageError(cmd, "--fixture must be one of: "+strings.Join(fixtures.Names(), ", "))
			}
			return a.serve(cmd.Context(), fixture, port, noOpen)
		},
	}
	serve.Flags().IntVarP(&port, "port", "p", 8787, "IPv4 loopback port; 0 chooses an available port")
	serve.Flags().BoolVar(&noOpen, "no-open", false, "Print the URL without opening a browser")
	serve.Flags().StringVar(&fixture, "fixture", "", "Use embedded demonstration data; name defaults to showcase when omitted")
	_ = serve.RegisterFlagCompletionFunc("fixture", cobra.FixedCompletions(fixtures.Names(), cobra.ShellCompDirectiveNoFileComp))
	_ = serve.RegisterFlagCompletionFunc("port", cobra.NoFileCompletions)
	root.AddCommand(auth, serve)

	// Keep Cobra's shell-specific instructions and generators, with the same
	// argument validation as the application commands.
	root.InitDefaultCompletionCmd()
	for _, cmd := range root.Commands() {
		if cmd.Name() == "completion" {
			cmd.Args, cmd.RunE = commandArgs, showHelp
			for _, shell := range cmd.Commands() {
				shell.Args = commandArgs
			}
		}
	}
	root.SetHelpCommand(&cobra.Command{
		Use: "help [command]", Short: "Show help for any command",
		Example: "  ldm help serve\n  ldm help auth set",
		Args:    cobra.ArbitraryArgs,
		ValidArgsFunction: func(_ *cobra.Command, args []string, prefix string) ([]cobra.Completion, cobra.ShellCompDirective) {
			target := helpTarget(root, args)
			var completions []cobra.Completion
			if target != nil {
				for _, child := range target.Commands() {
					if !child.Hidden && strings.HasPrefix(child.Name(), prefix) {
						completions = append(completions, cobra.CompletionWithDesc(child.Name(), child.Short))
					}
				}
			}
			return completions, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			target := helpTarget(root, args)
			if target == nil {
				return usageError(root, "unknown help topic")
			}
			target.InitDefaultHelpFlag()
			return target.Help()
		},
	})
	return root
}

func showHelp(cmd *cobra.Command, _ []string) error { return cmd.Help() }

func helpTarget(root *cobra.Command, args []string) *cobra.Command {
	target := root
	for _, arg := range args {
		var next *cobra.Command
		for _, child := range target.Commands() {
			if !child.Hidden && child.Name() == arg {
				next = child
				break
			}
		}
		if next == nil {
			return nil
		}
		target = next
	}
	return target
}

func usageError(cmd *cobra.Command, message string) error {
	return fmt.Errorf("%s\nRun '%s --help' for usage and examples.", message, cmd.CommandPath())
}

func commandArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	message := "this command does not accept positional arguments"
	if cmd.HasSubCommands() {
		message = "unknown command"
		cmd.SuggestionsMinimumDistance = 2
		if suggestions := cmd.SuggestionsFor(args[0]); len(suggestions) > 0 {
			// Suggestions contain registered command names, never user input.
			message += "; did you mean " + strings.Join(suggestions, " or ") + "?"
		}
	}
	if cmd.Name() == "auth" || (cmd.Parent() != nil && cmd.Parent().Name() == "auth") {
		message += "; API keys are entered privately with 'ldm auth set', never as arguments"
	}
	return usageError(cmd, message)
}

func flagError(cmd *cobra.Command, err error) error {
	// Only flag definitions are trusted; the original error can contain a key.
	var missing *pflag.ValueRequiredError
	var invalid *pflag.InvalidValueError
	switch {
	case errors.As(err, &missing):
		return usageError(cmd, "--"+missing.GetFlag().Name+" requires a value")
	case errors.As(err, &invalid):
		flag := invalid.GetFlag()
		if flag.Name == "port" {
			return usageError(cmd, "--port must be a whole number between 0 and 65535")
		}
		return usageError(cmd, "--"+flag.Name+" requires a valid "+flag.Value.Type()+" value")
	default:
		return usageError(cmd, "unknown or malformed option")
	}
}

func (a application) validCompletion(args []string) bool {
	if len(args) == 0 {
		return false
	}
	root := a.command()
	root.InitDefaultHelpCmd()
	cmd, remaining, err := root.Find(args[:len(args)-1])
	if err != nil {
		return false
	}
	cmd.InitDefaultHelpFlag()
	word := args[len(args)-1]
	// Cobra interprets the last flag-shaped token as a completion target,
	// even when pflag would consume it as a preceding string flag's value.
	// Validate that target and parse the arguments Cobra will actually use.
	if strings.HasPrefix(word, "-") {
		if name, _, hasValue := strings.Cut(word, "="); hasValue && completionFlag(cmd, name) == nil {
			return false
		}
	} else if len(remaining) > 0 {
		previous := remaining[len(remaining)-1]
		if previous != "--" && len(previous) > 1 && strings.HasPrefix(previous, "-") && !strings.Contains(previous, "=") {
			flag := completionFlag(cmd, previous)
			if flag == nil {
				return false
			}
			if flag.NoOptDefVal == "" {
				// A value-taking flag is removed while its value is completed.
				// A boolean flag remains part of the parsed command line.
				remaining = remaining[:len(remaining)-1]
			}
		}
	}
	if err := cmd.ParseFlags(remaining); err != nil {
		return false
	}
	return cmd.ValidateArgs(cmd.Flags().Args()) == nil
}

func completionFlag(cmd *cobra.Command, token string) *pflag.Flag {
	if strings.HasPrefix(token, "--") {
		return cmd.Flags().Lookup(token[2:])
	}
	if len(token) > 1 && token[0] == '-' {
		// Cobra targets the last shorthand in a group for value completion.
		return cmd.Flags().ShorthandLookup(token[len(token)-1:])
	}
	return nil
}
