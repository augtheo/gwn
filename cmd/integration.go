package cmd

import (
	"fmt"

	"github.com/augtheo/gwn/internal/integration"
	"github.com/spf13/cobra"
)

var integrationCmd = &cobra.Command{
	Use:   "integration",
	Short: "manage editor/agent integrations that report agent state to gwn",
}

var integrationInstallCmd = &cobra.Command{
	Use:   "install <target>",
	Short: "install an integration (currently: opencode)",
	Args:  cobra.ExactArgs(1),
	RunE:  runIntegrationInstall,
}

func init() {
	integrationCmd.AddCommand(integrationInstallCmd)
	rootCmd.AddCommand(integrationCmd)
}

func runIntegrationInstall(cmd *cobra.Command, args []string) error {
	switch args[0] {
	case "opencode":
		dest, err := integration.InstallOpencode()
		if err != nil {
			return err
		}
		fmt.Printf("installed opencode plugin to %s\n", dest)
		fmt.Println("agents launched via gwn will now report idle/working/blocked state.")
		return nil
	default:
		return fmt.Errorf("unknown integration %q (supported: opencode)", args[0])
	}
}
