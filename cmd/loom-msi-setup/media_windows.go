//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func within(path, root string) bool {
	return strings.EqualFold(path, root) ||
		strings.HasPrefix(strings.ToLower(path), strings.ToLower(root)+`\`)
}

func validateMediaLocations(o installOptions) error {
	for _, path := range []string{o.download, o.library} {
		for _, folder := range []*windows.KNOWNFOLDERID{
			windows.FOLDERID_Windows, windows.FOLDERID_ProgramFiles,
			windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramData, windows.FOLDERID_UserProfiles,
		} {
			root, err := windows.KnownFolderPath(folder, 0)
			if err != nil {
				return err
			}
			if within(path, root) || within(root, path) {
				return errors.New("media folders must be dedicated locations outside Windows, Program Files, ProgramData and user profiles")
			}
		}
	}
	if within(o.download, o.library) || within(o.library, o.download) {
		return errors.New("download and library folders must not contain each other")
	}
	return nil
}

// Consent covers exactly these two rooted trees. Pin both complete trees before
// changing any existing ACL. Never use path-based recursive ACL propagation:
// every descendant is opened relative to its pinned parent without following
// reparse points, and each approved object's DACL is set independently.
// Maintenance is read-only, including all existing descendants.
func prepareMedia(o installOptions, initialize bool) error {
	if err := validateMediaLocations(o); err != nil {
		return err
	}
	var ancestors []windows.Handle
	var roots []windows.Handle
	var rootParents []windows.Handle
	defer func() { closeHandles(ancestors) }()
	defer func() { closeHandles(roots) }()
	for _, path := range []string{o.download, o.library} {
		handles, err := openParent(filepath.Dir(path), initialize)
		if err != nil {
			return fmt.Errorf("media parent must already exist and be safe: %w", err)
		}
		ancestors = append(ancestors, handles...)
		parent := handles[len(handles)-1]
		h, err := openMediaRelative(parent, filepath.Base(path), true, initialize)
		if initialize && errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
			sd, sdErr := windows.SecurityDescriptorFromString(managedSDDL(true))
			if sdErr != nil {
				return sdErr
			}
			h, err = openMediaObject(parent, filepath.Base(path), true, true, true, sd)
		}
		if err != nil {
			return fmt.Errorf("selected media folder: %w; close media writers and choose dedicated, safe NTFS folders", err)
		}
		roots = append(roots, h)
		rootParents = append(rootParents, parent)
	}
	plan, err := snapshotMedia(roots, initialize)
	if err != nil {
		return err
	}
	defer plan.close()
	for i, path := range []string{o.download, o.library} {
		plan[i].parent, plan[i].name = rootParents[i], filepath.Base(path)
	}
	return plan.apply(initialize)
}
