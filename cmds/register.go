package cmds

import (
	_ "neo/cmds/download"
	_ "neo/cmds/general"
	_ "neo/cmds/group"
	_ "neo/cmds/media"

	// Disabled: WhatsApp dropped interactive messages. Kept for a possible
	// comeback; see the note in cmds/minigame/minigame.go.
	// _ "neo/cmds/minigame"
	_ "neo/cmds/misc"
)
