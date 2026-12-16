package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

type versionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	GoVersion string `json:"go_version"`
	Dirty     bool   `json:"dirty"`
}

func currentVersion() versionInfo {
	info := versionInfo{
		Version:   version,
		Commit:    commit,
		Date:      date,
		GoVersion: runtime.Version(),
		Dirty:     strings.HasSuffix(version, "-dirty") || strings.HasSuffix(version, "+dirty"),
	}
	if version != "dev" {
		return info
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	var revision, vcsTime, modified string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.time":
			vcsTime = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	short := revision
	if len(short) > 7 {
		short = short[:7]
	}
	if short != "" {
		if info.Commit == "" {
			info.Commit = short
		}
		if info.Date == "" {
			info.Date = vcsTime
		}
		if modified == "true" {
			info.Dirty = true
		}
	}
	if bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		info.Version = strings.TrimPrefix(bi.Main.Version, "v")
		if strings.HasSuffix(info.Version, "+dirty") || strings.HasSuffix(info.Version, "-dirty") {
			info.Dirty = true
		}
		return info
	}
	if short == "" {
		return info
	}
	info.Version = "dev+" + short
	if info.Dirty {
		info.Version += "-dirty"
	}
	return info
}

func formatVersion(info versionInfo) string {
	commit := info.Commit
	if commit == "" {
		commit = "unknown"
	}
	date := info.Date
	if date == "" {
		date = "unknown"
	}
	return fmt.Sprintf("%s (commit %s, built %s, %s)", info.Version, commit, date, info.GoVersion)
}
