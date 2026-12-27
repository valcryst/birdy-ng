package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func (a *app) newCommand() *cobra.Command {
	var label, file string
	cmd := &cobra.Command{
		Use:   "new LAB",
		Short: "Create a lab from a BGP topology",
		Long: "Create a lab from a BGP topology. Without --topology it starts as a small multihomed\n" +
			"network that you adapt with 'labrunner-ng topology edit LAB'.",
		Args: cobra.ExactArgs(1),
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			var text []byte
			var err error
			if file != "" {
				text, err = os.ReadFile(file)
			} else {
				topo, draftErr := a.svc.NewTopology()
				if draftErr != nil {
					return draftErr
				}
				text, err = topo.Marshal()
			}
			if err != nil {
				return err
			}
			if err := a.svc.CreateLab(args[0], label, text); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s\n", args[0])
			return a.printTopologyNotes(cmd, args[0], nil)
		}),
	}
	cmd.Flags().StringVar(&label, "label", "", "display name")
	cmd.Flags().StringVar(&file, "topology", "", "use this topology file")
	return cmd
}

func (a *app) topologyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "topology", Short: "Show or edit the BGP topology of a lab"}
	cmd.AddCommand(
		&cobra.Command{
			Use: "show LAB", Short: "Print the topology", Args: cobra.ExactArgs(1), ValidArgsFunction: a.completeLab,
			RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
				text, err := a.svc.TopologyText(args[0])
				if err != nil {
					return err
				}
				_, err = cmd.OutOrStdout().Write(text)
				return err
			}),
		},
		&cobra.Command{
			Use: "edit LAB", Short: "Edit the topology in $EDITOR and regenerate the lab", Args: cobra.ExactArgs(1), ValidArgsFunction: a.completeLab,
			RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
				text, err := a.svc.TopologyText(args[0])
				if err != nil {
					return err
				}
				return editLoop(cmd, text, func(edited []byte) error {
					kept, err := a.svc.UpdateTopology(args[0], edited)
					if err != nil {
						return err
					}
					return a.printTopologyNotes(cmd, args[0], kept)
				})
			}),
		},
	)
	return cmd
}

func (a *app) printTopologyNotes(cmd *cobra.Command, id string, kept []string) error {
	topo, err := a.svc.Topology(id)
	if err != nil {
		return err
	}
	out := cmd.ErrOrStderr()
	for _, warning := range topo.Warnings() {
		fmt.Fprintln(out, "Note:", warning)
	}
	for _, f := range kept {
		fmt.Fprintf(out, "Note: %s has your own changes and was not updated\n", f)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Apply with: labrunner-ng rebuild %s\n", id)
	return nil
}
