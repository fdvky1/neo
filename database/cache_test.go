package database

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeMemcached speaks just enough of the text protocol for set/get.
func fakeMemcached(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	var mu sync.Mutex
	store := map[string][]byte{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					f := strings.Fields(strings.TrimSpace(line))
					if len(f) == 0 {
						continue
					}
					switch f[0] {
					case "delete":
						mu.Lock()
						_, ok := store[f[1]]
						delete(store, f[1])
						mu.Unlock()
						if ok {
							fmt.Fprint(conn, "DELETED\r\n")
						} else {
							fmt.Fprint(conn, "NOT_FOUND\r\n")
						}
					case "set":
						size, _ := strconv.Atoi(f[4])
						buf := make([]byte, size+2)
						if _, err := r.Read(buf); err != nil {
							return
						}
						mu.Lock()
						store[f[1]] = buf[:size]
						mu.Unlock()
						fmt.Fprint(conn, "STORED\r\n")
					case "get", "gets":
						mu.Lock()
						val, ok := store[f[1]]
						mu.Unlock()
						if ok {
							fmt.Fprintf(conn, "VALUE %s 0 %d 1\r\n%s\r\nEND\r\n", f[1], len(val), val)
						} else {
							fmt.Fprint(conn, "END\r\n")
						}
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestCacheServesReadsWithoutDB(t *testing.T) {
	openTestDB(t)
	InitCache(fakeMemcached(t))

	TrackUser("628@s.whatsapp.net", "111@lid", "Ani")
	// Remove the row: a second read can only succeed from the cache.
	DB.Exec("DELETE FROM users")

	var u User
	if !recall("user:lid:111@lid", &u) || u.PushName != "Ani" {
		t.Fatalf("cache miss after TrackUser: %+v", u)
	}
	if _, found := findUser("628@s.whatsapp.net", "111@lid"); !found {
		t.Error("findUser did not fall back to the cache")
	}
	// No duplicate row is created while the cached identity is in front.
	TrackUser("628@s.whatsapp.net", "111@lid", "Ani")
	var users []User
	DB.Find(&users)
	if len(users) != 0 {
		t.Errorf("cache path inserted %d rows, want 0", len(users))
	}
}
