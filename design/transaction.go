package design

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
)

const txnDir = ".gofig-txn"
const stateFile = ".gofig-state"

var ErrBusy = errors.New("GoFig directory has an active or interrupted transaction")
var ErrRevisionConflict = errors.New("GoFig directory revision conflict")

type journalEntry struct {
	Name    string `json:"name"`
	HadOld  bool   `json:"hadOld"`
	HasNew  bool   `json:"hasNew"`
	OldHash string `json:"oldHash,omitempty"`
	NewHash string `json:"newHash,omitempty"`
}
type journal struct {
	Version int            `json:"version"`
	Phase   string         `json:"phase"`
	Entries []journalEntry `json:"entries"`
}
type dirChange struct {
	name   string
	next   []byte
	hasNew bool
}

func changesFor(old, next *Document) ([]dirChange, error) {
	if !sameCompatibility(old, next) {
		return nil, errors.New("compatibility source is immutable")
	}
	if old.manifest.DocumentID != next.manifest.DocumentID {
		return nil, errors.New("directory identity mismatch")
	}
	changes := []dirChange{}
	for _, id := range keys(old.nodes, next.nodes) {
		a, aok := old.nodes[id]
		b, bok := next.nodes[id]
		if !bok {
			changes = append(changes, dirChange{name: recordPath(id)})
			continue
		}
		raw, e := canonical(b)
		if e != nil {
			return nil, e
		}
		if len(raw) > maxJSONBytes {
			return nil, errors.New("node record too large")
		}
		if aok {
			before, e := canonical(a)
			if e != nil {
				return nil, e
			}
			if bytes.Equal(before, raw) {
				continue
			}
		}
		changes = append(changes, dirChange{name: recordPath(id), next: raw, hasNew: true})
	}
	for _, id := range keys(old.assets, next.assets) {
		_, aok := old.assets[id]
		b, bok := next.assets[id]
		if !bok {
			return nil, errors.New("implicit asset deletion is not allowed")
		}
		if !aok {
			changes = append(changes, dirChange{name: assetPath(id), next: b, hasNew: true})
		}
	}
	a, e := canonical(old.manifest)
	if e != nil {
		return nil, e
	}
	b, e := canonical(next.manifest)
	if e != nil {
		return nil, e
	}
	if !bytes.Equal(a, b) {
		changes = append(changes, dirChange{name: "manifest.json", next: b, hasNew: true})
	}
	return changes, nil
}
func rootRead(root *os.Root, name string, limit int64) ([]byte, error) {
	info, e := root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid transaction file")
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(data)) != info.Size() || int64(len(data)) > limit {
		return nil, errors.New("transaction file length changed")
	}
	return data, nil
}
func rootWrite(root *os.Root, name string, data []byte) error {
	if e := root.MkdirAll(path.Dir(name), 0700); e != nil {
		return e
	}
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(data); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	return f.Close()
}
func checkParents(root *os.Root, name string) error {
	for p := path.Dir(name); p != "."; p = path.Dir(p) {
		info, e := root.Lstat(p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("transaction parent is not a real directory")
		}
	}
	return nil
}
func atomicRootWrite(root *os.Root, name string, data []byte) error {
	if e := checkParents(root, name); e != nil {
		return e
	}
	if e := root.MkdirAll(path.Dir(name), 0700); e != nil {
		return e
	}
	id, e := newID()
	if e != nil {
		return e
	}
	temporary := txnDir + "/pending-" + id
	if e = rootWrite(root, temporary, data); e != nil {
		return e
	}
	defer root.Remove(temporary)
	return root.Rename(temporary, name)
}
func sha(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func backupPath(index int, side string) string {
	return txnDir + "/" + side + "/" + strconv.Itoa(index)
}
func writeJournal(root *os.Root, j journal) error {
	b, e := canonical(j)
	if e != nil {
		return e
	}
	if len(b) > maxJSONBytes*8 {
		return errors.New("journal too large")
	}
	return atomicRootWrite(root, txnDir+"/journal.json", b)
}
func readJournal(root *os.Root) (journal, error) {
	var j journal
	b, e := rootRead(root, txnDir+"/journal.json", maxJSONBytes*8)
	if e != nil {
		return j, e
	}
	if e = json.Unmarshal(b, &j, json.RejectUnknownMembers(true)); e != nil {
		return j, e
	}
	if j.Version != 1 || (j.Phase != "prepared" && j.Phase != "committed") || len(j.Entries) > maxEntries {
		return j, errors.New("invalid directory journal")
	}
	seen := map[string]bool{}
	for _, entry := range j.Entries {
		if _, e := entryLimit(entry.Name); e != nil {
			return j, e
		}
		if seen[entry.Name] || !entry.HadOld && !entry.HasNew || entry.HadOld && !validHex(entry.OldHash, 64) || entry.HasNew && !validHex(entry.NewHash, 64) {
			return j, errors.New("invalid journal entry")
		}
		seen[entry.Name] = true
	}
	return j, nil
}
func readState(root *os.Root) (string, error) {
	b, e := rootRead(root, stateFile, 64)
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	value := strings.TrimSpace(string(b))
	if !validID(value) {
		return "", errors.New("invalid directory generation")
	}
	return value, nil
}
func advanceState(root *os.Root) error {
	id, e := newID()
	if e != nil {
		return e
	}
	return atomicRootWrite(root, stateFile, []byte(id+"\n"))
}
func busy(root *os.Root) error {
	_, e := root.Lstat(txnDir)
	if e == nil {
		return ErrBusy
	}
	if os.IsNotExist(e) {
		return nil
	}
	return e
}
func replay(root *os.Root, j journal, restore bool) error {
	for i, entry := range j.Entries {
		limit, e := entryLimit(entry.Name)
		if e != nil {
			return e
		}
		if e = checkParents(root, entry.Name); e != nil {
			return e
		}
		exists, hash, side := entry.HasNew, entry.NewHash, "new"
		if restore {
			exists, hash, side = entry.HadOld, entry.OldHash, "old"
		}
		if !exists {
			e = root.Remove(entry.Name)
			if e != nil && !os.IsNotExist(e) {
				return e
			}
			continue
		}
		data, e := rootRead(root, backupPath(i, side), limit)
		if e != nil {
			return e
		}
		if sha(data) != hash {
			return errors.New("transaction backup hash mismatch")
		}
		if e = atomicRootWrite(root, entry.Name, data); e != nil {
			return e
		}
	}
	return nil
}

// UpdateDirectory commits only changed records/assets. An exclusive journal
// blocks readers during writes; optimistic revision prevents lost updates.
// A failed process leaves a recoverable journal. External Git writes must not
// run concurrently with GoFig. The journal covers process interruption, not a
// guarantee of power-loss durability on every filesystem.
func UpdateDirectory(ctx context.Context, rootPath, expected string, next *Document) (int, error) {
	if expected == "" {
		return 0, errors.New("expected directory revision required")
	}
	info, e := os.Lstat(rootPath)
	if e != nil {
		return 0, e
	}
	if !info.IsDir() {
		return 0, errors.New("in-place update requires directory")
	}
	root, e := os.OpenRoot(rootPath)
	if e != nil {
		return 0, e
	}
	defer root.Close()
	if e = root.Mkdir(txnDir, 0700); e != nil {
		if os.IsExist(e) {
			return 0, ErrBusy
		}
		return 0, e
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.RemoveAll(txnDir)
		}
	}()
	old, e := openDirectory(ctx, rootPath, true)
	if e != nil {
		return 0, e
	}
	revision, e := old.Revision(ctx)
	if e != nil {
		return 0, e
	}
	if revision != expected {
		return 0, ErrRevisionConflict
	}
	if e = next.Validate(ctx); e != nil {
		return 0, e
	}
	changes, e := changesFor(old, next)
	if e != nil {
		return 0, e
	}
	if len(changes) == 0 {
		if e = root.RemoveAll(txnDir); e != nil {
			return 0, e
		}
		cleanup = false
		return 0, nil
	}
	j := journal{Version: 1, Phase: "prepared", Entries: make([]journalEntry, 0, len(changes))}
	for i, c := range changes {
		if e = ctx.Err(); e != nil {
			return 0, e
		}
		limit, e := entryLimit(c.name)
		if e != nil {
			return 0, e
		}
		if e = checkParents(root, c.name); e != nil {
			return 0, e
		}
		oldData, e := rootRead(root, c.name, limit)
		entry := journalEntry{Name: c.name, HasNew: c.hasNew, HadOld: e == nil}
		if e != nil && !os.IsNotExist(e) {
			return 0, e
		}
		if entry.HadOld {
			entry.OldHash = sha(oldData)
			if e = rootWrite(root, backupPath(i, "old"), oldData); e != nil {
				return 0, e
			}
		}
		if c.hasNew {
			if int64(len(c.next)) > limit {
				return 0, errors.New("record limit")
			}
			entry.NewHash = sha(c.next)
			if e = rootWrite(root, backupPath(i, "new"), c.next); e != nil {
				return 0, e
			}
		}
		j.Entries = append(j.Entries, entry)
	}
	if e = writeJournal(root, j); e != nil {
		return 0, e
	}
	// From this point a crash must retain the journal. Any normal failure
	// restores the exact previous bytes before removing it.
	cleanup = false
	rollback := func(cause error) (int, error) {
		if e := replay(root, j, true); e != nil {
			return 0, errors.Join(cause, fmt.Errorf("rollback failed: %w", e))
		}
		if e := advanceState(root); e != nil {
			return 0, errors.Join(cause, e)
		}
		cleanup = true
		return 0, cause
	}
	if e = ctx.Err(); e != nil {
		return rollback(e)
	}
	if e = replay(root, j, false); e != nil {
		return rollback(e)
	}
	loaded, e := openDirectory(ctx, rootPath, true)
	if e != nil {
		return rollback(e)
	}
	got, e := loaded.Revision(ctx)
	if e != nil {
		return rollback(e)
	}
	want, e := next.Revision(ctx)
	if e != nil {
		return rollback(e)
	}
	if got != want {
		return rollback(errors.New("post-write revision mismatch"))
	}
	if e = advanceState(root); e != nil {
		return rollback(e)
	}
	j.Phase = "committed"
	if e = writeJournal(root, j); e != nil {
		return rollback(e)
	}
	if e = root.RemoveAll(txnDir); e != nil {
		return 0, e
	}
	cleanup = false
	return len(changes), nil
}

// RecoverDirectory restores an interrupted prepared transaction, or removes
// an already committed journal. The caller must establish no writer is live.
func RecoverDirectory(ctx context.Context, rootPath string) error {
	info, e := os.Lstat(rootPath)
	if e != nil {
		return e
	}
	if !info.IsDir() {
		return errors.New("recovery requires directory")
	}
	root, e := os.OpenRoot(rootPath)
	if e != nil {
		return e
	}
	defer root.Close()
	txnInfo, e := root.Lstat(txnDir)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if !txnInfo.IsDir() {
		return errors.New("invalid transaction marker")
	}
	j, e := readJournal(root)
	if os.IsNotExist(e) {
		return root.RemoveAll(txnDir)
	} // no prepared journal: no writes
	if e != nil {
		return e
	}
	if j.Phase == "prepared" {
		if e = replay(root, j, true); e != nil {
			return e
		}
		if e = advanceState(root); e != nil {
			return e
		}
	}
	if _, e = openDirectory(ctx, rootPath, true); e != nil {
		return e
	}
	return root.RemoveAll(txnDir)
}
