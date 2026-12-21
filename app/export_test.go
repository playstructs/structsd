package app

import "structs/app/upgrades"

// UpgradeKeepers exposes what real upgrade handlers are given, so that a
// rehearsal fails if the application stops wiring one of them.
func (app *App) UpgradeKeepers() *upgrades.Keepers { return app.upgradeKeepers() }
