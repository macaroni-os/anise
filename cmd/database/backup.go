/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package cmd_database

import (
	"path/filepath"

	"github.com/macaroni-os/anise/pkg/config"
	. "github.com/macaroni-os/anise/pkg/logger"
	pkg "github.com/macaroni-os/anise/pkg/package"
	installer "github.com/macaroni-os/anise/pkg/v2/installer"

	"github.com/spf13/cobra"
)

func NewDatabaseBackupCommand(cfg *config.AniseConfig) *cobra.Command {
	var ans = &cobra.Command{
		Use:   "backup",
		Short: "Backup the system DB",
		Long: `Creates a backup of the system database under the directory "backups" of the database path:

		$ anise database backup

To maintain only the last 5 backups (included the new one):

		$ anise database backup --retention 5`,
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			retention, _ := cmd.Flags().GetInt("retention")
			if retention < 0 {
				Fatal("Invalid retention value. It must be greater than or equal to 0.")
			}

			aManager := installer.NewArtifactsManager(cfg)
			defer aManager.Close()

			aManager.Setup()

			db, ok := aManager.Database.(*pkg.BoltDatabase)
			if !ok {
				Fatal("Backup is supported only with the boltdb database engine.")
			}

			dir := filepath.Join(
				cfg.GetSystem().GetSystemRepoDatabaseDirPath(), "backups")

			backup, err := db.Backup(dir)
			if err != nil {
				Fatal("Error on create backup: " + err.Error())
			}
			Info("Backup", backup, "created.")

			removed, err := pkg.PurgeBackups(dir, retention)
			for _, f := range removed {
				Info("Backup", f, "removed.")
			}
			if err != nil {
				Fatal("Error on purge old backups: " + err.Error())
			}
		},
	}

	ans.Flags().Int("retention", 0,
		"Number of backups to maintain, included the new one. With 0 all backups are maintained.")

	return ans
}
