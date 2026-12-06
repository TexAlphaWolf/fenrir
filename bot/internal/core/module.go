// Package core holds what every Fenrir module shares: the application context,
// per-server settings and the module contract.
package core

import (
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
)

// Module is one self-contained feature area of Fenrir (levels, tts, ...).
//
// A module declares its slash commands, registers their handlers on the router
// and, optionally, listens to gateway events. Modules never talk to each other
// directly: they share state only through the App.
type Module interface {
	// Name is the stable identifier stored in the database (lowercase, no spaces).
	Name() string
	// Toggleable reports whether server admins may switch the module on and off.
	Toggleable() bool
	// DefaultEnabled is the state used until a server changes it.
	DefaultEnabled() bool
	// Commands returns the slash command definitions of the module.
	Commands() []discord.ApplicationCommandCreate
	// Register attaches the command handlers to the router.
	Register(r handler.Router)
}

// EventModule is implemented by modules that react to gateway events.
type EventModule interface {
	Module
	Listeners() []bot.EventListener
}

// Closer is implemented by modules holding resources that must be released on shutdown.
type Closer interface {
	Close()
}
