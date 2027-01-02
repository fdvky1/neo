package group

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	hc "neo/context"
	"neo/core"
	"neo/database"
)

var (
	// filterCache stores group filters: ChatJID -> key -> content.
	filterCache = make(map[string]map[string]string)
	cacheMu     sync.RWMutex
)

func filterUsage(ctx *hc.Ctx) string {
	prefix := ctx.Prefix()
	return fmt.Sprintf(`📋 *Filter grup*
Filter membalas otomatis saat ada yang mengetik kata kuncinya.

*Menambah / mengubah:*
%s filter add <kata>|<balasan>

*Melihat semua:*
%s filter list

*Menghapus:*
%s filter del <kata>

*Contoh:*
%s filter add rules|Baca rules dulu ya, pin di atas.`, prefix, prefix, prefix, prefix)
}

var filterCmd = &core.Command{
	Name:        "filter",
	Aliases:     []string{"f"},
	Description: "Membuat balasan otomatis untuk kata kunci di grup",
	Category:    "Group",
	Usage:       "filter add <kata>|<balasan>  |  filter del <kata>",
	Guide:       "Menambah dan menghapus filter hanya untuk admin grup; *list* bisa dipakai semua member.",
	Example:     "filter add rules|Baca rules dulu ya",
	Permissions: []core.Permission{core.PermissionGroupOnly},
	Run:         HandleFilterCommand,
}

func init() {
	core.Default.Register(filterCmd)
	core.Default.Use(FilterMiddleware)
}

// LoadCache loads all filters from DB into memory.
func LoadCache() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	filterCache = database.LoadFilters()
}

func HandleFilterCommand(ctx *hc.Ctx) {
	action := strings.ToLower(ctx.Arg(0))
	payload := strings.TrimSpace(ctx.ArgsFrom(1))
	chatID := ctx.ChatJID().String()

	// Filters make the bot post arbitrary text, so only admins may change
	// them, matching /enable and /set. Anyone can still list them.
	if action != "list" && !core.IsGroupAdmin(ctx.Client(), ctx.Event()) {
		ctx.Reply("Perintah ini hanya bisa dipakai oleh admin grup.")
		return
	}

	switch action {
	case "add":
		key, content, err := parseFilter(payload, hc.ParseMessageText(ctx.Event()))
		if err != nil {
			ctx.Usage(err.Error())
			return
		}
		saveFilter(chatID, key, content)
		ctx.Reply("✅ Filter *" + key + "* disimpan. Bot akan membalas pesan yang cocok.")

	case "del", "delete", "remove":
		key := strings.ToLower(payload)
		if key == "" {
			ctx.Usage("Kata kunci yang mau dihapus belum dikirim.")
			return
		}
		deleteFilter(chatID, key)
		ctx.Reply("🗑️ Filter *" + key + "* dihapus.")

	case "list":
		keys := filterKeys(chatID)
		if len(keys) == 0 {
			ctx.Reply("Belum ada filter di grup ini.\n\n" + filterUsage(ctx))
			return
		}
		ctx.Reply("📋 *Filter di grup ini:*\n• " + strings.Join(keys, "\n• "))

	default:
		ctx.Reply("⚠️ Aksi *" + action + "* tidak dikenal. Pakai *add*, *del*, atau *list*.\n\n" + filterUsage(ctx))
	}
}

// parseFilter reads the keyword from payload ("kata|balasan") and the reply from
// the raw message text, because payload has lost its original whitespace.
func parseFilter(payload, raw string) (key, content string, err error) {
	parts := strings.SplitN(payload, "|", 2)
	if len(parts) < 2 {
		return "", "", fmt.Errorf("Format filter salah. Pisahkan kata dan balasan dengan tanda *|*.")
	}
	key = strings.ToLower(strings.TrimSpace(parts[0]))
	_, content, _ = strings.Cut(raw, "|")
	if key == "" || strings.TrimSpace(content) == "" {
		return "", "", fmt.Errorf("Kata kunci atau balasan tidak boleh kosong.")
	}
	return key, content, nil
}

func saveFilter(chatID, key, content string) {
	database.SaveFilter(chatID, key, content)

	cacheMu.Lock()
	if filterCache[chatID] == nil {
		filterCache[chatID] = make(map[string]string)
	}
	filterCache[chatID][key] = content
	cacheMu.Unlock()
}

func deleteFilter(chatID, key string) {
	database.DeleteFilter(chatID, key)

	cacheMu.Lock()
	delete(filterCache[chatID], key)
	cacheMu.Unlock()
}

func filterKeys(chatID string) []string {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	keys := make([]string, 0, len(filterCache[chatID]))
	for key := range filterCache[chatID] {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func FilterMiddleware(ctx *hc.Ctx) bool {
	if !ctx.IsGroup() {
		return false
	}

	text := hc.ParseMessageText(ctx.Event())
	if text == "" || core.Default.IsCommand(text) {
		return false
	}

	lowerText := strings.ToLower(strings.TrimSpace(text))
	chatID := ctx.ChatJID().String()

	cacheMu.RLock()
	content, hasFilter := filterCache[chatID][lowerText]
	cacheMu.RUnlock()

	if hasFilter {
		ctx.Reply(content)
		return true
	}
	return false
}
