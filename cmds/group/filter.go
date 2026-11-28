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
	if prefix == "" {
		prefix = "."
	}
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

	var filters []database.Filter
	database.DB.Find(&filters)

	filterCache = make(map[string]map[string]string, len(filters))
	for _, f := range filters {
		if filterCache[f.GroupID] == nil {
			filterCache[f.GroupID] = make(map[string]string)
		}
		filterCache[f.GroupID][f.Key] = f.Content
	}
}

func HandleFilterCommand(ctx *hc.Ctx) {
	action := strings.ToLower(ctx.Arg(0))
	payload := strings.TrimSpace(strings.Join(ctx.Arguments()[min(1, len(ctx.Arguments())):], " "))
	chatID := ctx.ChatJID().String()

	switch action {
	case "add":
		key, content, err := parseFilter(payload)
		if err != nil {
			ctx.Usage(err.Error())
			return
		}
		saveFilter(chatID, key, content)
		ctx.Reply("✅ Filter *" + key + "* disimpan. Siapa pun yang mengetik *" + key + "* akan dibalas otomatis.")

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

// parseFilter splits "kata|balasan" and validates both parts.
func parseFilter(payload string) (key, content string, err error) {
	parts := strings.SplitN(payload, "|", 2)
	if len(parts) < 2 {
		return "", "", fmt.Errorf("Format filter salah. Pisahkan kata dan balasan dengan tanda *|*.")
	}
	key = strings.ToLower(strings.TrimSpace(parts[0]))
	content = strings.TrimSpace(parts[1])
	if key == "" || content == "" {
		return "", "", fmt.Errorf("Kata kunci atau balasan tidak boleh kosong.")
	}
	return key, content, nil
}

func saveFilter(chatID, key, content string) {
	// Assign rewrites the content when the key already exists.
	database.DB.Where(database.Filter{Key: key, GroupID: chatID}).
		Assign(database.Filter{Content: content}).
		FirstOrCreate(&database.Filter{Key: key, GroupID: chatID})

	cacheMu.Lock()
	if filterCache[chatID] == nil {
		filterCache[chatID] = make(map[string]string)
	}
	filterCache[chatID][key] = content
	cacheMu.Unlock()
}

func deleteFilter(chatID, key string) {
	database.DB.Where(database.Filter{Key: key, GroupID: chatID}).Delete(&database.Filter{})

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
