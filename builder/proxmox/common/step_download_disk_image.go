// Copyright IBM Corp. 2019, 2025
// SPDX-License-Identifier: MPL-2.0

package proxmox

import (
	"context"
	"encoding/hex"
	"fmt"
	"log"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Telmate/proxmox-api-go/proxmox"
	"github.com/hashicorp/go-getter/v2"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
)

type diskImageDownloader interface {
	GetItemListInterfaceArray(ctx context.Context, url string) ([]interface{}, error)
	PostWithTask(ctx context.Context, params map[string]interface{}, url string) (string, error)
	DeleteWithTask(ctx context.Context, url string) (string, error)
}

var _ diskImageDownloader = &proxmox.Client{}

// stepDownloadDiskImages has the Proxmox node download the import_url of each disk into the import content of
// import_storage_pool, and points the disk's import_from at the file. The node verifies the checksum.
type stepDownloadDiskImages struct {
	// resolveChecksum turns an import_checksum into a hex value and an algorithm. Replaced in tests.
	resolveChecksum func(ctx context.Context, url, checksum string) (string, string, error)
}

func (s *stepDownloadDiskImages) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	ui := state.Get("ui").(packersdk.Ui)
	client := state.Get("proxmoxClient").(diskImageDownloader)
	c := state.Get("config").(*Config)

	resolve := s.resolveChecksum
	if resolve == nil {
		resolve = resolveChecksum
	}
	for idx := range c.Disks {
		disk := &c.Disks[idx]
		if disk.ImportURL == "" {
			continue
		}
		volid, err := downloadDiskImage(ctx, ui, client, c.Node, *disk, resolve)
		if err != nil {
			err = fmt.Errorf("error downloading disk image %s: %s", disk.ImportURL, err)
			state.Put("error", err)
			ui.Error(err.Error())
			return multistep.ActionHalt
		}
		disk.ImportFrom = volid
	}
	return multistep.ActionContinue
}

func (s *stepDownloadDiskImages) Cleanup(multistep.StateBag) {}

func downloadDiskImage(ctx context.Context, ui packersdk.Ui, client diskImageDownloader, node string, disk diskConfig,
	resolve func(ctx context.Context, url, checksum string) (string, string, error)) (string, error) {
	params := map[string]interface{}{
		"content": "import",
		"url":     disk.ImportURL,
	}
	filename := disk.importFilename()
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	if disk.ImportChecksum != "none" {
		sum, algorithm, err := resolve(ctx, disk.ImportURL, disk.ImportChecksum)
		if err != nil {
			// Without the checksum the current release is unknown. An earlier download of this image is still
			// verified, so fall back to the newest one on the node rather than fail while the mirror is down.
			volid, lerr := newestImportFile(ctx, client, node, disk.ImportStoragePool, stem, ext)
			if lerr != nil || volid == "" {
				return "", fmt.Errorf("resolving import_checksum: %w", err)
			}
			ui.Sayf("Warning: resolving import_checksum failed (%s), using %s, the newest earlier download on node %s", err, volid, node)
			return volid, nil
		}
		params["checksum"] = sum
		params["checksum-algorithm"] = algorithm
		// The checksum in the name tells a later build whether the file on the node is the same image.
		filename = fmt.Sprintf("%s-%.12s%s", stem, sum, ext)
	}
	params["filename"] = filename
	volid := fmt.Sprintf("%s:import/%s", disk.ImportStoragePool, filename)

	exists, err := importFileExists(ctx, client, node, disk.ImportStoragePool, volid)
	if err != nil {
		return "", err
	}
	if exists {
		ui.Sayf("Disk image %s is already on node %s, reusing it", volid, node)
	} else {
		ui.Sayf("Downloading %s to %s on node %s", disk.ImportURL, volid, node)
		_, err = client.PostWithTask(ctx, params, fmt.Sprintf("/nodes/%s/storage/%s/download-url", node, disk.ImportStoragePool))
		if err != nil {
			// A build running in parallel may have downloaded the same file in the meantime, and Proxmox refuses to overwrite it.
			exists, lerr := importFileExists(ctx, client, node, disk.ImportStoragePool, volid)
			if lerr != nil || !exists {
				return "", err
			}
			log.Printf("download of %s failed (%s), but the file is there now, reusing it", volid, err)
		}
	}
	if disk.ImportChecksum != "none" {
		pruneImportFiles(ctx, ui, client, node, disk.ImportStoragePool, stem, ext, volid)
	}
	return volid, nil
}

// pruneImportFiles deletes earlier downloads of an image: files named <stem>-<12 hex characters><ext>. It keeps
// current and the newest other one, which the checksum fallback uses while the image mirror is down. A failed
// delete is only a warning: the build does not depend on it.
func pruneImportFiles(ctx context.Context, ui packersdk.Ui, client diskImageDownloader, node, storage, stem, ext, current string) {
	files, err := listImportFiles(ctx, client, node, storage)
	if err != nil {
		ui.Sayf("Warning: not removing earlier downloads of %s: %s", current, err)
		return
	}
	pattern := importFilePattern(storage, stem, ext)
	type file struct {
		volid string
		ctime float64
	}
	var earlier []file
	for _, f := range files {
		volid, _ := f["volid"].(string)
		ctime, _ := f["ctime"].(float64)
		if volid != current && pattern.MatchString(volid) {
			earlier = append(earlier, file{volid, ctime})
		}
	}
	sort.Slice(earlier, func(i, j int) bool { return earlier[i].ctime > earlier[j].ctime })
	for i := 1; i < len(earlier); i++ {
		url := fmt.Sprintf("/nodes/%s/storage/%s/content/%s", node, storage, earlier[i].volid)
		if _, err := client.DeleteWithTask(ctx, url); err != nil {
			ui.Sayf("Warning: removing earlier download %s failed: %s", earlier[i].volid, err)
			continue
		}
		ui.Sayf("Removed earlier download %s", earlier[i].volid)
	}
}

func importFilePattern(storage, stem, ext string) *regexp.Regexp {
	return regexp.MustCompile("^" + regexp.QuoteMeta(storage+":import/"+stem+"-") + "[0-9a-f]{12}" + regexp.QuoteMeta(ext) + "$")
}

func listImportFiles(ctx context.Context, client diskImageDownloader, node, storage string) ([]map[string]interface{}, error) {
	items, err := client.GetItemListInterfaceArray(ctx, fmt.Sprintf("/nodes/%s/storage/%s/content?content=import", node, storage))
	if err != nil {
		return nil, fmt.Errorf("listing import content of storage %s: %w", storage, err)
	}
	files := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]interface{}); ok {
			files = append(files, m)
		}
	}
	return files, nil
}

func importFileExists(ctx context.Context, client diskImageDownloader, node, storage, volid string) (bool, error) {
	files, err := listImportFiles(ctx, client, node, storage)
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if f["volid"] == volid {
			return true, nil
		}
	}
	return false, nil
}

// newestImportFile returns the most recently created earlier download of an image: a file named
// <stem>-<12 hex characters of its checksum><ext>. It returns "" when there is none.
func newestImportFile(ctx context.Context, client diskImageDownloader, node, storage, stem, ext string) (string, error) {
	files, err := listImportFiles(ctx, client, node, storage)
	if err != nil {
		return "", err
	}
	pattern := importFilePattern(storage, stem, ext)
	newest, newestCtime := "", -1.0
	for _, f := range files {
		volid, _ := f["volid"].(string)
		ctime, _ := f["ctime"].(float64)
		if pattern.MatchString(volid) && ctime > newestCtime {
			newest, newestCtime = volid, ctime
		}
	}
	return newest, nil
}

// resolveChecksum resolves a checksum in the iso_checksum format, including file: URLs, with go-getter, as
// DownloadISOOnPVE does.
func resolveChecksum(ctx context.Context, url, checksum string) (string, string, error) {
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	gc := getter.Client{}
	sum, err := gc.GetChecksum(ctx, &getter.Request{Src: url + sep + "checksum=" + checksum})
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(sum.Value), sum.Type, nil
}
