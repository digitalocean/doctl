/*
Copyright 2018 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
	http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

import (
	"github.com/digitalocean/doctl"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const harborNS = "genai.harbor"

// harborPreviewFlagKey is the viper key of the group-level --preview flag.
// One persistent flag serves every subcommand, so it does not use the
// per-command key AddBoolFlag would produce.
const harborPreviewFlagKey = harborNS + "." + doctl.ArgHarborPreview

// harborInteractiveHelp is the Harbor-only explanation of the global
// --interactive flag. The flag itself stays defined on the root command.
const harborInteractiveHelp = "The global `--interactive` flag only affects `dataset delete`, `job cancel`, and `job delete`, which ask before they proceed. It is true when stdout and stderr are both terminals. Pass `--force` on those commands to skip the prompt. Other Harbor commands ignore the flag."

// harborConfirmHelp is the prompt rule for a Harbor command that asks first.
const harborConfirmHelp = "This command asks for confirmation when `--interactive` is true, which is the default when stdout and stderr are both terminals. Pass `--force` to skip the prompt. With `--interactive=false`, or when stdout is not a terminal, the command stops unless `--force` is set."

// GenAI creates the genai command.
func GenAI() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "genai",
			Short: "Manage GenAI resources",
			Long: "The subcommands of `doctl genai` manage DigitalOcean GenAI resources.\n\n" +
				"Use `doctl genai harbor` to run Harbor agent benchmarks on DigitalOcean.",
			GroupID: manageResourcesGroup,
		},
	}

	cmd.AddCommand(Harbor())

	// `genai` used to be an alias of the hidden gradient command; keep its
	// deprecated forwarders reachable under the new name.
	cmd.AddCommand(deprecatedKnowledgeBaseCmd())
	cmd.AddCommand(deprecatedEvaluationSubcommand("scenario-set", "ss", "scenario-sets"))
	cmd.AddCommand(deprecatedEvaluationSubcommand("scenario-library", "sl"))
	cmd.AddCommand(deprecatedEvaluationSubcommand("simulation-run", "sim", "simulation-runs"))

	return cmd
}

// Harbor creates the genai harbor command.
func Harbor() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "harbor",
			Short: "Run Harbor agent benchmarks on DigitalOcean",
			Long: `The subcommands of ` + "`doctl genai harbor`" + ` publish Harbor datasets, run them on DigitalOcean models, and download the results.

Author and check a task on your own machine with the harbor CLI: ` + "`harbor task init`" + `, ` + "`harbor task start-env`" + `, ` + "`harbor run -a oracle`" + `, and ` + "`harbor lint`" + `. Then use doctl to publish the dataset, run agents, and download the job. Open the downloaded folder with ` + "`harbor view`" + `.

A task passed to ` + "`run`" + ` uses ` + "`-T`" + ` or ` + "`--task`" + `. ` + "`-t`" + ` is doctl's access token, not a task. ` + "`-t`" + ` and ` + "`DIGITALOCEAN_ACCESS_TOKEN`" + ` apply only while the ` + "`default`" + ` context is active. A named context uses the token saved for that context. To pass a token explicitly, run with ` + "`--context default`" + `.

` + harborInteractiveHelp,
		},
	}

	// Hidden until launch: the preview lane is gated by the genai_preview
	// feature flag and is only for testing before the production routes open.
	cmd.PersistentFlags().Bool(doctl.ArgHarborPreview, false, "Send requests to the preview deployment of the Harbor API")
	cmd.PersistentFlags().MarkHidden(doctl.ArgHarborPreview)
	viper.BindPFlag(harborPreviewFlagKey, cmd.PersistentFlags().Lookup(doctl.ArgHarborPreview))

	cmd.AddCommand(HarborDatasetCmd())
	HarborRunCmd(cmd)
	cmd.AddCommand(HarborJobCmd())

	return cmd
}
