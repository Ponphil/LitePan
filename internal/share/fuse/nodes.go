//go:build fuse

package fuse

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"litepan/internal/domain"
	"litepan/internal/playback"
)

type cloudDir struct {
	fs.Inode
	b    *backend
	item domain.FileItem
}

var (
	_ fs.NodeLookuper  = (*cloudDir)(nil)
	_ fs.NodeReaddirer = (*cloudDir)(nil)
	_ fs.NodeGetattrer = (*cloudDir)(nil)
	_ fs.NodeOpendirer = (*cloudDir)(nil)
	_ fs.NodeMkdirer   = (*cloudDir)(nil)
	_ fs.NodeCreater   = (*cloudDir)(nil)
	_ fs.NodeUnlinker  = (*cloudDir)(nil)
	_ fs.NodeRmdirer   = (*cloudDir)(nil)
	_ fs.NodeRenamer   = (*cloudDir)(nil)
)

func (d *cloudDir) id() string {
	return d.b.snapshot(&d.item).ID
}

func (d *cloudDir) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	fillDirAttr(&out.Attr, d.b, d.b.snapshot(&d.item))
	return 0
}

func (d *cloudDir) Opendir(_ context.Context) syscall.Errno { return 0 }

func (d *cloudDir) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	items, err := d.b.deps.Files.List(ctx, d.b.accountID(), d.id(), false)
	if err != nil {
		return nil, errnoFor(err)
	}
	entries := make([]fuse.DirEntry, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		mode := fuse.S_IFREG
		if it.IsDir {
			mode = fuse.S_IFDIR
		}
		seen[it.Name] = struct{}{}
		entries = append(entries, fuse.DirEntry{
			Name: it.Name,
			Mode: uint32(mode),
			Ino:  fileIno(d.b.accountID(), it.ID),
		})
	}
	// 合并本会话内已创建、但网盘列表尚未可见的 staging 文件，保证刚写入的文件立即可见。
	for name, ch := range d.Children() {
		if _, ok := seen[name]; ok {
			continue
		}
		if _, ok := ch.Operations().(*stagingFile); ok && !d.retireStaging(ctx, name, ch) {
			entries = append(entries, fuse.DirEntry{
				Name: name,
				Mode: fuse.S_IFREG,
				Ino:  ch.StableAttr().Ino,
			})
			seen[name] = struct{}{}
		}
	}
	return fs.NewListDirStream(entries), 0
}

func (d *cloudDir) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	// 先查本会话内存节点：刚创建、尚未在网盘列表可见的 staging 文件与新建目录优先命中。
	if ch := d.GetChild(name); ch != nil {
		if n, ok := ch.Operations().(*stagingFile); ok {
			if !d.retireStaging(ctx, name, ch) {
				var a fuse.AttrOut
				if errno := n.Getattr(ctx, nil, &a); errno != 0 {
					return nil, errno
				}
				out.Attr = a.Attr
				return ch, 0
			}
		}
		if item := remoteItem(ch); item != nil {
			fillEntryAttr(out, d.b, d.b.snapshot(item))
			return ch, 0
		}
	}
	item, errno := d.lookupChildItem(ctx, name)
	if errno != 0 {
		return nil, errno
	}
	child := d.newChild(ctx, item)
	if child == nil {
		return nil, syscall.EIO
	}
	fillEntryAttr(out, d.b, item)
	return child, 0
}

// remoteItem 返回驻留节点的元数据地址，访问其内容须持有挂载的 itemMu。
func remoteItem(ch *fs.Inode) *domain.FileItem {
	switch n := ch.Operations().(type) {
	case *cloudDir:
		return &n.item
	case *cloudFile:
		return &n.item
	}
	return nil
}

func (d *cloudDir) newChild(ctx context.Context, item domain.FileItem) *fs.Inode {
	ino := fileIno(d.b.accountID(), item.ID)
	if item.IsDir {
		return d.NewPersistentInode(ctx, &cloudDir{b: d.b, item: item}, fs.StableAttr{
			Ino:  ino,
			Mode: fuse.S_IFDIR,
		})
	}
	return d.NewPersistentInode(ctx, &cloudFile{b: d.b, item: item}, fs.StableAttr{
		Ino:  ino,
		Mode: fuse.S_IFREG,
	})
}

func (d *cloudDir) Mkdir(ctx context.Context, name string, _ uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	name, errno := normalizeChildName(name)
	if errno != 0 {
		return nil, errno
	}
	item, err := d.b.deps.Files.CreateFolder(ctx, d.b.accountID(), d.id(), name)
	if err != nil {
		return nil, errnoFor(err)
	}
	if item == nil {
		return nil, syscall.EIO
	}
	child := d.newChild(ctx, *item)
	if child == nil {
		return nil, syscall.EIO
	}
	fillEntryAttr(out, d.b, *item)
	return child, 0
}

func (d *cloudDir) Unlink(ctx context.Context, name string) syscall.Errno {
	name, errno := normalizeChildName(name)
	if errno != 0 {
		return errno
	}
	if ch := d.GetChild(name); ch != nil {
		if st, ok := ch.Operations().(*stagingFile); ok {
			if !d.retireStaging(ctx, name, ch) {
				return d.unlinkStaging(st)
			}
		}
	}
	item, errno := d.lookupChildItem(ctx, name)
	if errno != 0 {
		return errno
	}
	if item.IsDir {
		return syscall.EISDIR
	}
	if err := d.b.deps.Files.DeleteFiles(ctx, d.b.accountID(), []string{item.ID}, d.id()); err != nil {
		return errnoFor(err)
	}
	return 0
}

func (d *cloudDir) Rmdir(ctx context.Context, name string) syscall.Errno {
	name, errno := normalizeChildName(name)
	if errno != 0 {
		return errno
	}
	if ch := d.GetChild(name); ch != nil {
		if dir, ok := ch.Operations().(*cloudDir); ok {
			for _, child := range ch.Children() {
				if st, ok := child.Operations().(*stagingFile); ok {
					st.mu.RLock()
					pending := st.taskID == ""
					st.mu.RUnlock()
					if pending {
						return syscall.ENOTEMPTY
					}
				}
			}
			return d.deleteEmptyDir(ctx, dir.id())
		}
	}
	item, errno := d.lookupChildItem(ctx, name)
	if errno != 0 {
		return errno
	}
	if !item.IsDir {
		return syscall.ENOTDIR
	}
	return d.deleteEmptyDir(ctx, item.ID)
}

func (d *cloudDir) deleteEmptyDir(ctx context.Context, dirID string) syscall.Errno {
	items, err := d.b.deps.Files.List(ctx, d.b.accountID(), dirID, true)
	if err != nil {
		return errnoFor(err)
	}
	if len(items) > 0 {
		return syscall.ENOTEMPTY
	}
	if err := d.b.deps.Files.DeleteFiles(ctx, d.b.accountID(), []string{dirID}, d.id()); err != nil {
		return errnoFor(err)
	}
	return 0
}

func (d *cloudDir) Rename(ctx context.Context, name string, newParent fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	name, errno := normalizeChildName(name)
	if errno != 0 {
		return errno
	}
	newName, errno = normalizeChildName(newName)
	if errno != 0 {
		return errno
	}
	if flags != 0 {
		return syscall.EINVAL
	}
	targetDir, ok := newParent.(*cloudDir)
	if !ok {
		return syscall.EXDEV
	}
	if targetDir.b.mount == nil || d.b.mount == nil || targetDir.b.mount.ID != d.b.mount.ID {
		return syscall.EXDEV
	}
	// 目标名冲突检查（内存节点优先）。
	if targetDir.GetChild(newName) != nil {
		return syscall.EEXIST
	}
	if _, found, errno := targetDir.lookupChildItemIfExists(ctx, newName); errno != 0 {
		return errno
	} else if found {
		return syscall.EEXIST
	}
	// 源优先取本会话内存节点：刚创建、尚未在网盘列表可见的 staging 文件与新建目录。
	if src := d.GetChild(name); src != nil {
		if st, ok := src.Operations().(*stagingFile); ok {
			if !d.retireStaging(ctx, name, src) {
				return d.renameStaging(ctx, st, targetDir, newName)
			}
			src = d.GetChild(name)
		}
		if src != nil {
			if cached := remoteItem(src); cached != nil {
				old := d.b.snapshot(cached)
				updated, errno := d.renameRemote(ctx, old, targetDir, newName)
				if errno != 0 {
					return errno
				}
				d.b.itemMu.Lock()
				// 仅更新位置，保留 Open 并发补齐的文件大小。
				cached.ID, cached.Name = updated.ID, updated.Name
				if old.IsDir && old.IDKind == domain.IDPath && old.ID != updated.ID {
					rebaseChildren(src, old.ID, updated.ID, path.Join(targetDir.targetDisplayPath(), newName))
				}
				d.b.itemMu.Unlock()
				return 0
			}
		}
	}
	item, errno := d.lookupChildItem(ctx, name)
	if errno != 0 {
		return errno
	}
	_, errno = d.renameRemote(ctx, item, targetDir, newName)
	return errno
}

// go-fuse 会迁移目录节点，但已查找的后代仍保留旧路径。调用方持有 itemMu。
func rebaseChildren(dir *fs.Inode, oldID, newID, displayPath string) {
	for name, ch := range dir.Children() {
		if st, ok := ch.Operations().(*stagingFile); ok {
			st.mu.Lock()
			st.parentID, st.displayPath = newID, displayPath
			st.mu.Unlock()
			continue
		}
		item := remoteItem(ch)
		if item == nil || item.IDKind != domain.IDPath {
			continue
		}
		suffix, ok := strings.CutPrefix(item.ID, strings.TrimSuffix(oldID, "/")+"/")
		if !ok {
			continue
		}
		prev := item.ID
		item.ID = strings.TrimSuffix(newID, "/") + "/" + suffix
		if item.IsDir {
			rebaseChildren(ch, prev, item.ID, path.Join(displayPath, name))
		}
	}
}

// renameStaging 处理暂存文件改名，并同步未开始的上传任务。
func (d *cloudDir) renameStaging(ctx context.Context, st *stagingFile, targetDir *cloudDir, newName string) syscall.Errno {
	newTarget, newDisplay := "", ""
	if targetID := targetDir.id(); targetID != d.id() {
		newTarget, newDisplay = targetID, targetDir.targetDisplayPath()
	}
	st.mu.RLock()
	oldName, taskID, uploads := st.name, st.taskID, st.uploads
	st.mu.RUnlock()
	if taskID != "" && uploads != nil && (newTarget != "" || oldName != newName) {
		renamed, err := uploads.RenameTask(ctx, taskID, newName, newTarget, newDisplay)
		if err != nil {
			return errnoFor(err)
		}
		// 任务已清理或正在上传，不能只改临时节点名。
		if !renamed {
			return syscall.EBUSY
		}
	}
	st.mu.Lock()
	st.name = newName
	if newTarget != "" {
		st.parentID, st.displayPath = newTarget, newDisplay
	}
	st.mu.Unlock()
	return 0
}

// renameRemote 对网盘上已存在的文件或目录执行移动与改名。
func (d *cloudDir) renameRemote(ctx context.Context, item domain.FileItem, targetDir *cloudDir, newName string) (domain.FileItem, syscall.Errno) {
	sourceID, targetID := d.id(), targetDir.id()
	if targetID == sourceID && item.Name == newName {
		return item, 0
	}
	if item.IsDir && targetID == item.ID {
		return item, syscall.EINVAL
	}
	updated, err := d.b.deps.Files.MoveAndRenameFile(ctx, d.b.accountID(), item, sourceID, targetID, newName, false)
	if err != nil {
		return item, errnoFor(err)
	}
	return updated, 0
}

// unlinkStaging 删除本会话内刚创建、尚未在网盘列表可见的 staging 文件：
// 取消对应的上传任务并清理本地临时文件。
func (d *cloudDir) unlinkStaging(st *stagingFile) syscall.Errno {
	st.mu.Lock()
	taskID, uploads := st.taskID, st.uploads
	tempPath := st.tempPath
	st.mu.Unlock()
	if taskID != "" && uploads != nil {
		if _, err := uploads.Delete(context.Background(), taskID, false); err != nil {
			if d.b.deps.Log != nil {
				d.b.deps.Log.Warn("FUSE staging unlink 取消上传任务失败",
					"task_id", taskID,
					"err", err,
				)
			}
			return errnoFor(err)
		}
	}
	if tempPath != "" {
		_ = os.Remove(tempPath)
	}
	return 0
}

func (d *cloudDir) lookupChildItem(ctx context.Context, name string) (domain.FileItem, syscall.Errno) {
	item, found, errno := d.lookupChildItemIfExists(ctx, name)
	if errno != 0 {
		return domain.FileItem{}, errno
	}
	if !found {
		return domain.FileItem{}, syscall.ENOENT
	}
	return item, 0
}

func (d *cloudDir) lookupChildItemIfExists(ctx context.Context, name string) (domain.FileItem, bool, syscall.Errno) {
	items, err := d.b.deps.Files.List(ctx, d.b.accountID(), d.id(), false)
	if err != nil {
		return domain.FileItem{}, false, errnoFor(err)
	}
	for _, it := range items {
		if it.Name == name {
			return it, true, 0
		}
	}
	return domain.FileItem{}, false, 0
}

func normalizeChildName(name string) (string, syscall.Errno) {
	if strings.TrimSpace(name) == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return "", syscall.EINVAL
	}
	return name, 0
}

type cloudFile struct {
	fs.Inode
	b    *backend
	item domain.FileItem
}

var (
	_ fs.NodeGetattrer = (*cloudFile)(nil)
	_ fs.NodeOpener    = (*cloudFile)(nil)
	_ fs.NodeReader    = (*cloudFile)(nil)
	_ fs.FileReleaser  = (*remoteHandle)(nil)
)

func (f *cloudFile) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	fillFileAttr(&out.Attr, f.b, f.b.snapshot(&f.item))
	return 0
}

func (f *cloudFile) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY {
		return nil, 0, syscall.EROFS
	}
	if f.b.deps.Playback == nil {
		return nil, 0, syscall.EIO
	}
	reader, err := f.b.deps.Playback.OpenRemoteReader(ctx, f.b.accountID(), f.b.snapshot(&f.item).ID, "")
	if err != nil {
		return nil, 0, errnoFor(err)
	}
	if size := reader.Size(); size > 0 {
		f.b.itemMu.Lock()
		f.item.Size = size
		f.b.itemMu.Unlock()
	}
	return &remoteHandle{reader: reader}, 0, 0
}

func (f *cloudFile) Read(ctx context.Context, fh fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h, ok := fh.(*remoteHandle)
	if !ok || h.reader == nil {
		return nil, syscall.EIO
	}
	var n int
	var err error
	if rc := f.b.deps.ReadCache; rc != nil && rc.Enabled(ctx) {
		n, err = rc.ReadAt(ctx, f.b.accountID(), f.b.snapshot(&f.item).ID, dest, off, h.reader.ReadAt)
	} else {
		n, err = h.reader.ReadAt(dest, off)
	}
	if n > 0 {
		return fuse.ReadResultData(dest[:n]), 0
	}
	if err == io.EOF {
		return fuse.ReadResultData(nil), 0
	}
	if err != nil {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(nil), 0
}

type remoteHandle struct {
	reader *playback.RemoteReader
}

func (h *remoteHandle) Release(_ context.Context) syscall.Errno {
	if h == nil || h.reader == nil {
		return 0
	}
	_ = h.reader.Close()
	h.reader = nil
	return 0
}

func fillDirAttr(out *fuse.Attr, b *backend, item domain.FileItem) {
	out.Mode = b.mount.DirMode & 0o7777
	out.Nlink = 2
	out.Uid = b.mount.UID
	out.Gid = b.mount.GID
	if !item.ModTime.IsZero() {
		sec := uint64(item.ModTime.Unix())
		out.Mtime = sec
		out.Atime = sec
		out.Ctime = sec
	} else {
		sec := uint64(time.Now().Unix())
		out.Mtime = sec
		out.Atime = sec
		out.Ctime = sec
	}
}

func fillFileAttr(out *fuse.Attr, b *backend, item domain.FileItem) {
	out.Mode = b.mount.FileMode & 0o7777
	out.Nlink = 1
	out.Uid = b.mount.UID
	out.Gid = b.mount.GID
	out.Size = uint64(item.Size)
	if !item.ModTime.IsZero() {
		sec := uint64(item.ModTime.Unix())
		out.Mtime = sec
		out.Atime = sec
		out.Ctime = sec
	}
	const bs = 4096
	out.Blksize = bs
	if item.Size > 0 {
		out.Blocks = (uint64(item.Size) + bs - 1) / bs
	}
}

func fillEntryAttr(out *fuse.EntryOut, b *backend, item domain.FileItem) {
	if item.IsDir {
		fillDirAttr(&out.Attr, b, item)
	} else {
		fillFileAttr(&out.Attr, b, item)
	}
}

func errnoFor(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	if errors.Is(err, syscall.ENOSPC) {
		return syscall.ENOSPC
	}
	if errors.Is(err, syscall.EDQUOT) {
		return syscall.EDQUOT
	}
	if errors.Is(err, syscall.EFBIG) {
		return syscall.EFBIG
	}
	if ae, ok := domain.AsAppError(err); ok {
		switch ae.Code {
		case domain.CodeNotFound:
			return syscall.ENOENT
		case domain.CodePermissionDenied:
			return syscall.EACCES
		case domain.CodeValidation:
			return syscall.EINVAL
		}
	}
	return syscall.EIO
}
