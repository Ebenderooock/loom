//go:build windows

package main

import (
	"errors"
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
