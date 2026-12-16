package codeindex

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// indexCacheVersion is folded into every cache key; bump it whenever
// Symbol's shape or parseFile's own logic changes meaningfully, so a
// stale entry from an older version of this package is never reused.
const indexCacheVersion = "1"

// cachedFile is one file's already-parsed result, as stored under
// .specpin/cache/index/ -- everything buildFromFiles needs to skip
// parsing that file again, keyed by its content and import path
// (both below), never by anything that can go stale on its own.
type cachedFile struct {
	Symbols []Symbol          `json:"symbols"`
	Src     map[string]string `json:"src"`
}

// gitBlobHash returns the hash git itself would assign data as a
// blob object (sha1("blob " + len(data) + "\x00" + data), git's own
// stable, public object format) -- computed locally so a live
// working-tree file (hashed here, after Build already read it) and
// the same content fetched from a historical commit (hashed by
// git's own `ls-tree`, BuildAt) land on the identical cache entry,
// with no git call needed to confirm it.
func gitBlobHash(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func cacheKey(blobHash, importPath string) string {
	h := sha256.Sum256([]byte(blobHash + "\x00" + importPath + "\x00" + indexCacheVersion))
	return hex.EncodeToString(h[:])
}

func cachePath(root, key string) string {
	return filepath.Join(root, ".specpin", "cache", "index", key+".json")
}

// readFileCache returns the cached result for blobHash+importPath
// under root, and whether it was found. A miss -- including a
// corrupted or unreadable entry -- is never an error: losing the
// cache costs time, never correctness, the same rule every other
// cache in this project already follows.
func readFileCache(root, blobHash, importPath string) (cachedFile, bool) {
	data, err := os.ReadFile(cachePath(root, cacheKey(blobHash, importPath)))
	if err != nil {
		return cachedFile{}, false
	}
	var cf cachedFile
	if err := json.Unmarshal(data, &cf); err != nil {
		return cachedFile{}, false
	}
	return cf, true
}

// writeFileCache best-efforts writing a cache entry, through a temp
// file and a rename so a crash never leaves a half-written one
// behind. Any failure (a read-only filesystem, say) is silently
// ignored -- this is a performance cache, never a correctness
// dependency, so nothing here is allowed to fail a build.
func writeFileCache(root, blobHash, importPath string, cf cachedFile) {
	data, err := json.Marshal(cf)
	if err != nil {
		return
	}
	path := cachePath(root, cacheKey(blobHash, importPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return
	}
	tmp.Close()
	os.Rename(tmp.Name(), path)
}
