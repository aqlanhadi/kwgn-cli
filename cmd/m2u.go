package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/aqlanhadi/kwgn-cli/integrations/m2u"
	"github.com/spf13/cobra"
)

var m2uCmd = &cobra.Command{
	Use:          "m2u",
	SilenceUsage: true,
	Short:        "Read balances and recent transactions from Maybank2u by watching a window you use",
	Long: `Maybank2u is read in your own browser by the kwgn extension
(integrations/m2u/extension: load it unpacked in chrome://extensions). Once you
are logged in it copies the balances and transactions the pages load and sends
them to kwgn-ledger. This command only inspects saved captures.

  kwgn m2u show F   print what a saved capture holds`,
}

var m2uShowCmd = &cobra.Command{
	Use:   "show <capture.json>",
	Short: "Print what a saved capture holds",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := m2u.Load(args[0])
		if err != nil {
			return err
		}
		s := m2u.Parse(c)
		if j, _ := cmd.Flags().GetBool("json"); j {
			b, _ := json.MarshalIndent(s, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		printSnapshot(s)
		return nil
	},
}

func printSnapshot(s *m2u.Snapshot) {
	fmt.Fprintln(os.Stderr)
	for _, a := range s.Accounts {
		fmt.Fprintln(os.Stderr, a.Summary())
	}
	for _, w := range s.Warnings {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}
}

func init() {
	rootCmd.AddCommand(m2uCmd)
	m2uCmd.AddCommand(m2uShowCmd)
	m2uShowCmd.Flags().Bool("json", false, "print the parsed snapshot as JSON")
}
