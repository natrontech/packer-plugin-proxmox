// Copyright IBM Corp. 2019, 2025
// SPDX-License-Identifier: MPL-2.0

package proxmox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Telmate/proxmox-api-go/proxmox"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiskImportConfig(t *testing.T) {
	testCases := []struct {
		name          string
		disk          map[string]interface{}
		expectedError string
	}{
		{
			name: "import_from without disk_size",
			disk: map[string]interface{}{"storage_pool": "ceph", "import_from": "local:import/noble.qcow2"},
		},
		{
			name: "import_from with an absolute path",
			disk: map[string]interface{}{"storage_pool": "ceph", "import_from": "/var/lib/vz/import/noble.qcow2"},
		},
		{
			name:          "import_from that is no volume",
			disk:          map[string]interface{}{"storage_pool": "ceph", "import_from": "noble.qcow2"},
			expectedError: `import_from "noble.qcow2" must be a volume`,
		},
		{
			name: "import_url with checksum, pool and filename",
			disk: map[string]interface{}{
				"storage_pool": "ceph", "disk_size": "15G",
				"import_url":          "https://cloud-images.example/noble-minimal-cloudimg-amd64.img",
				"import_checksum":     "file:https://cloud-images.example/SHA256SUMS",
				"import_storage_pool": "local",
				"import_filename":     "noble-minimal-cloudimg-amd64.qcow2",
			},
		},
		{
			name: "import_url ending in a known extension needs no filename",
			disk: map[string]interface{}{
				"storage_pool":        "ceph",
				"import_url":          "https://cloud.example/debian-13-genericcloud-amd64.qcow2?x=1",
				"import_checksum":     "none",
				"import_storage_pool": "local",
			},
		},
		{
			name: "import_url ending in .img needs a filename",
			disk: map[string]interface{}{
				"storage_pool":        "ceph",
				"import_url":          "https://cloud-images.example/noble-minimal-cloudimg-amd64.img",
				"import_checksum":     "none",
				"import_storage_pool": "local",
			},
			expectedError: `import file name "noble-minimal-cloudimg-amd64.img" must end in .qcow2, .raw, .vmdk`,
		},
		{
			name: "import_url without checksum",
			disk: map[string]interface{}{
				"storage_pool": "ceph", "import_url": "https://x/a.qcow2", "import_storage_pool": "local",
			},
			expectedError: "import_checksum must be set with import_url",
		},
		{
			name: "import_url without import_storage_pool",
			disk: map[string]interface{}{
				"storage_pool": "ceph", "import_url": "https://x/a.qcow2", "import_checksum": "none",
			},
			expectedError: "import_storage_pool must be set with import_url",
		},
		{
			name: "import_from and import_url together",
			disk: map[string]interface{}{
				"storage_pool": "ceph", "import_from": "local:import/a.qcow2",
				"import_url": "https://x/a.qcow2", "import_checksum": "none", "import_storage_pool": "local",
			},
			expectedError: "import_from and import_url cannot be used together",
		},
		{
			name:          "import options without import_url",
			disk:          map[string]interface{}{"storage_pool": "ceph", "disk_size": "10G", "import_storage_pool": "local"},
			expectedError: "require import_url",
		},
		{
			name:          "malformed disk_size on an imported disk",
			disk:          map[string]interface{}{"storage_pool": "ceph", "import_from": "local:import/a.qcow2", "disk_size": "15GB"},
			expectedError: "disk_size of an imported disk must be a number",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mandatoryConfig(t)
			cfg["disks"] = []map[string]interface{}{tc.disk}

			var c Config
			_, _, err := c.Prepare(&c, cfg)
			if tc.expectedError == "" {
				require.NoError(t, err)
				assert.True(t, c.HasImportedDisk())
				return
			}
			assert.ErrorContains(t, err, tc.expectedError)
		})
	}
}

func TestDiskImportKeepsImageSizeByDefault(t *testing.T) {
	cfg := mandatoryConfig(t)
	cfg["disks"] = []map[string]interface{}{
		{"storage_pool": "ceph", "import_from": "local:import/a.qcow2"},
		{"storage_pool": "ceph"},
	}
	var c Config
	_, _, err := c.Prepare(&c, cfg)
	require.NoError(t, err)
	assert.Equal(t, "", c.Disks[0].Size)
	assert.Equal(t, "20G", c.Disks[1].Size)
}

func TestGenerateProxmoxDisksImport(t *testing.T) {
	disks := []diskConfig{
		{Type: "scsi", StoragePool: "ceph", Size: "15G", DiskFormat: "raw", ImportFrom: "local:import/a.qcow2"},
		{Type: "scsi", StoragePool: "ceph", Size: "40G", DiskFormat: "raw"},
		{Type: "virtio", StoragePool: "ceph", DiskFormat: "raw", ImportFrom: "local:import/b.raw", Index: "3"},
	}
	errs, _, storages := generateProxmoxDisks(disks, nil, nil)
	require.Nil(t, errs)

	// The imported disk is created at the image size: no size is sent, only import-from.
	assert.Equal(t, "local:import/a.qcow2", storages.Scsi.Disk_0.Disk.ImportFrom)
	assert.Equal(t, proxmox.QemuDiskSize(0), storages.Scsi.Disk_0.Disk.SizeInKibibytes)
	assert.Equal(t, "", storages.Scsi.Disk_1.Disk.ImportFrom)
	assert.Equal(t, proxmox.QemuDiskSize(40*1048576), storages.Scsi.Disk_1.Disk.SizeInKibibytes)
	assert.Equal(t, "local:import/b.raw", storages.VirtIO.Disk_3.Disk.ImportFrom)
	assert.NoError(t, storages.Scsi.Disk_0.Disk.Validate())

	assert.Equal(t, "scsi0", disks[0].AssignedDeviceIndex)
	assert.Equal(t, "scsi1", disks[1].AssignedDeviceIndex)
	assert.Equal(t, "virtio3", disks[2].AssignedDeviceIndex)
}

type resizerMock struct {
	config  map[string]interface{}
	resized map[string]string
}

func (m *resizerMock) GetVmConfig(context.Context, *proxmox.VmRef) (map[string]interface{}, error) {
	return m.config, nil
}

func (m *resizerMock) ResizeQemuDiskRaw(_ context.Context, _ *proxmox.VmRef, disk string, size string) (interface{}, error) {
	m.resized[disk] = size
	return "OK", nil
}

func TestResizeImportedDisks(t *testing.T) {
	mock := &resizerMock{
		config: map[string]interface{}{
			"scsi0":   "ceph:vm-100-disk-0,iothread=1,size=3584M",
			"scsi1":   "ceph:vm-100-disk-1,size=20G",
			"scsi2":   "ceph:vm-100-disk-2,size=3221225472",
			"virtio0": "ceph:vm-100-disk-3,size=3221225473",
		},
		resized: map[string]string{},
	}
	disks := []diskConfig{
		{ImportFrom: "local:import/a.qcow2", Size: "15G", AssignedDeviceIndex: "scsi0"},
		{ImportFrom: "local:import/b.qcow2", Size: "10G", AssignedDeviceIndex: "scsi1"}, // image larger than disk_size
		{ImportFrom: "local:import/c.qcow2", Size: "3G", AssignedDeviceIndex: "scsi2"},  // same size, in bytes
		{ImportFrom: "local:import/d.qcow2", Size: "4G", AssignedDeviceIndex: "virtio0"},
		{ImportFrom: "local:import/e.qcow2", AssignedDeviceIndex: "scsi3"}, // no disk_size, keeps image size
		{Size: "40G", AssignedDeviceIndex: "scsi4"},                        // not imported
	}

	warnings, err := resizeImportedDisks(context.Background(), mock, proxmox.NewVmRef(100), disks)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"scsi0": "15G", "virtio0": "4G"}, mock.resized)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "disk_size 10G of scsi1 is smaller than the imported image")

	_, err = resizeImportedDisks(context.Background(), mock, proxmox.NewVmRef(100),
		[]diskConfig{{ImportFrom: "local:import/a.qcow2", Size: "15G", AssignedDeviceIndex: "scsi9"}})
	assert.ErrorContains(t, err, "cannot read the size of scsi9")
}

type downloaderMock struct {
	files      []string
	ctimes     map[string]float64
	posts      []map[string]interface{}
	postURL    string
	postErr    error
	postAddsTo bool // the failing download still leaves the file, as a parallel build would
	deleted    []string
	deleteErr  error
}

func (m *downloaderMock) DeleteWithTask(_ context.Context, url string) (string, error) {
	if m.deleteErr != nil {
		return "", m.deleteErr
	}
	volid := url[strings.Index(url, "/content/")+len("/content/"):]
	m.deleted = append(m.deleted, volid)
	m.files = slices.DeleteFunc(m.files, func(f string) bool { return f == volid })
	return "OK", nil
}

func (m *downloaderMock) GetItemListInterfaceArray(context.Context, string) ([]interface{}, error) {
	items := []interface{}{}
	for _, f := range m.files {
		items = append(items, map[string]interface{}{"volid": f, "ctime": m.ctimes[f]})
	}
	return items, nil
}

func (m *downloaderMock) PostWithTask(_ context.Context, params map[string]interface{}, url string) (string, error) {
	m.posts = append(m.posts, params)
	m.postURL = url
	if m.postErr == nil || m.postAddsTo {
		m.files = append(m.files, "local:import/"+params["filename"].(string))
	}
	return "OK", m.postErr
}

func runDownloadStep(t *testing.T, mock *downloaderMock, disk diskConfig) (*Config, multistep.StepAction) {
	t.Helper()
	return runDownloadStepWith(t, mock, disk, func(context.Context, string, string) (string, string, error) {
		return "0123456789abcdef0123", "sha256", nil
	})
}

func runDownloadStepWith(t *testing.T, mock *downloaderMock, disk diskConfig,
	resolve func(context.Context, string, string) (string, string, error)) (*Config, multistep.StepAction) {
	t.Helper()
	c := &Config{Node: "pve1", Disks: []diskConfig{disk}}
	state := new(multistep.BasicStateBag)
	state.Put("ui", packersdk.TestUi(t))
	state.Put("config", c)
	state.Put("proxmoxClient", mock)
	step := &stepDownloadDiskImages{resolveChecksum: resolve}
	return c, step.Run(context.Background(), state)
}

func TestDownloadDiskImage(t *testing.T) {
	disk := diskConfig{
		StoragePool: "ceph", ImportURL: "https://x/noble-minimal-cloudimg-amd64.img",
		ImportChecksum: "file:https://x/SHA256SUMS", ImportStoragePool: "local", ImportFilename: "noble-minimal.qcow2",
	}

	mock := &downloaderMock{}
	c, action := runDownloadStep(t, mock, disk)
	require.Equal(t, multistep.ActionContinue, action)
	assert.Equal(t, "local:import/noble-minimal-0123456789ab.qcow2", c.Disks[0].ImportFrom)
	assert.Equal(t, "/nodes/pve1/storage/local/download-url", mock.postURL)
	require.Len(t, mock.posts, 1)
	assert.Equal(t, map[string]interface{}{
		"content": "import", "url": disk.ImportURL, "filename": "noble-minimal-0123456789ab.qcow2",
		"checksum": "0123456789abcdef0123", "checksum-algorithm": "sha256",
	}, mock.posts[0])

	// A second build finds the file and does not download it again.
	_, action = runDownloadStep(t, mock, disk)
	require.Equal(t, multistep.ActionContinue, action)
	assert.Len(t, mock.posts, 1)
}

func TestDownloadDiskImageWithoutChecksum(t *testing.T) {
	mock := &downloaderMock{}
	c, action := runDownloadStep(t, mock, diskConfig{
		StoragePool: "ceph", ImportURL: "https://x/debian-13-genericcloud-amd64.qcow2", ImportChecksum: "none", ImportStoragePool: "local",
	})
	require.Equal(t, multistep.ActionContinue, action)
	assert.Equal(t, "local:import/debian-13-genericcloud-amd64.qcow2", c.Disks[0].ImportFrom)
	assert.NotContains(t, mock.posts[0], "checksum")
}

func TestDownloadDiskImageParallelBuild(t *testing.T) {
	disk := diskConfig{StoragePool: "ceph", ImportURL: "https://x/a.qcow2", ImportChecksum: "none", ImportStoragePool: "local"}

	mock := &downloaderMock{postErr: errors.New("refusing to override existing file"), postAddsTo: true}
	c, action := runDownloadStep(t, mock, disk)
	require.Equal(t, multistep.ActionContinue, action)
	assert.Equal(t, "local:import/a.qcow2", c.Disks[0].ImportFrom)

	mock = &downloaderMock{postErr: errors.New("checksum mismatch")}
	_, action = runDownloadStep(t, mock, disk)
	assert.Equal(t, multistep.ActionHalt, action)
}

func TestDownloadDiskImageChecksumUnreachable(t *testing.T) {
	disk := diskConfig{
		StoragePool: "ceph", ImportURL: "https://x/noble-minimal-cloudimg-amd64.img",
		ImportChecksum: "file:https://x/SHA256SUMS", ImportStoragePool: "local", ImportFilename: "noble-minimal.qcow2",
	}
	unreachable := func(context.Context, string, string) (string, string, error) {
		return "", "", errors.New("dial tcp: no route to host")
	}

	// Falls back to the newest earlier download of this image; other images and other names do not count.
	mock := &downloaderMock{ctimes: map[string]float64{
		"local:import/noble-minimal-aaaaaaaaaaaa.qcow2":   100,
		"local:import/noble-minimal-bbbbbbbbbbbb.qcow2":   200,
		"local:import/debian-13-cccccccccccc.qcow2":       300,
		"local:import/noble-minimal.qcow2":                400,
		"other:import/noble-minimal-dddddddddddd.qcow2":   500,
		"local:import/noble-minimal-eeeeeeeeeeee.qcow2.x": 600,
	}}
	for f := range mock.ctimes {
		mock.files = append(mock.files, f)
	}
	c, action := runDownloadStepWith(t, mock, disk, unreachable)
	require.Equal(t, multistep.ActionContinue, action)
	assert.Equal(t, "local:import/noble-minimal-bbbbbbbbbbbb.qcow2", c.Disks[0].ImportFrom)
	assert.Empty(t, mock.posts)

	// Without an earlier download the build fails.
	_, action = runDownloadStepWith(t, &downloaderMock{}, disk, unreachable)
	assert.Equal(t, multistep.ActionHalt, action)
}

func TestDownloadDiskImagePrunesEarlierDownloads(t *testing.T) {
	disk := diskConfig{
		StoragePool: "ceph", ImportURL: "https://x/noble-minimal-cloudimg-amd64.img",
		ImportChecksum: "file:https://x/SHA256SUMS", ImportStoragePool: "local", ImportFilename: "noble-minimal.qcow2",
	}
	earlier := map[string]float64{
		"local:import/noble-minimal-aaaaaaaaaaaa.qcow2": 100,
		"local:import/noble-minimal-bbbbbbbbbbbb.qcow2": 300, // newest earlier one, kept for the checksum fallback
		"local:import/noble-minimal-cccccccccccc.qcow2": 200,
		"local:import/debian-13-dddddddddddd.qcow2":     50, // another image
		"local:import/noble-minimal.qcow2":              10, // not named by the plugin
	}
	newMock := func() *downloaderMock {
		m := &downloaderMock{ctimes: map[string]float64{}}
		for f, c := range earlier {
			m.files = append(m.files, f)
			m.ctimes[f] = c
		}
		return m
	}

	// After a new download.
	mock := newMock()
	_, action := runDownloadStep(t, mock, disk)
	require.Equal(t, multistep.ActionContinue, action)
	assert.ElementsMatch(t, []string{"local:import/noble-minimal-aaaaaaaaaaaa.qcow2", "local:import/noble-minimal-cccccccccccc.qcow2"}, mock.deleted)
	assert.ElementsMatch(t, []string{
		"local:import/noble-minimal-0123456789ab.qcow2", "local:import/noble-minimal-bbbbbbbbbbbb.qcow2",
		"local:import/debian-13-dddddddddddd.qcow2", "local:import/noble-minimal.qcow2",
	}, mock.files)

	// When reusing the current file, as a build after a failed cleanup would.
	mock = newMock()
	mock.files = append(mock.files, "local:import/noble-minimal-0123456789ab.qcow2")
	mock.ctimes["local:import/noble-minimal-0123456789ab.qcow2"] = 400
	_, action = runDownloadStep(t, mock, disk)
	require.Equal(t, multistep.ActionContinue, action)
	assert.Empty(t, mock.posts)
	assert.Len(t, mock.deleted, 2)

	// A failed delete does not fail the build.
	mock = newMock()
	mock.deleteErr = errors.New("403 Permission check failed")
	_, action = runDownloadStep(t, mock, disk)
	assert.Equal(t, multistep.ActionContinue, action)

	// The checksum fallback deletes nothing: the current release is unknown.
	mock = newMock()
	_, action = runDownloadStepWith(t, mock, disk, func(context.Context, string, string) (string, string, error) {
		return "", "", errors.New("unreachable")
	})
	require.Equal(t, multistep.ActionContinue, action)
	assert.Empty(t, mock.deleted)

	// Without a checksum the file names carry none, so nothing is pruned.
	mock = newMock()
	_, action = runDownloadStep(t, mock, diskConfig{StoragePool: "ceph", ImportURL: "https://x/noble-minimal.qcow2", ImportChecksum: "none", ImportStoragePool: "local"})
	require.Equal(t, multistep.ActionContinue, action)
	assert.Empty(t, mock.deleted)
}
