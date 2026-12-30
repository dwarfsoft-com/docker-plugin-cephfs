package volume

import (
	"fmt"
	"log"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boltdb/bolt"
	plugin "github.com/docker/go-plugins-helpers/volume"
	"gopkg.in/ini.v1"
)

type Volume struct {
	ClientName string
	MountPoint string
	CreatedAt  string
	Status     map[string]interface{}

	MountOpts      string
	RemotePath     string
	Subfolder      string
	Servers        []string
	ClusterName    string
	ConfigPath     string
	Keyring        string
	CreateMount    bool
	SnapshotMode   string
	SnapshotRO     bool
	CephFS         string
	SubvolumeGroup string
	SubvolumeName  string
	SnapshotName   string
	CloneName      string
	CloneTimeout   time.Duration

	Connections int
}

type Driver struct {
	ConfigPath         string
	ClientName         string
	ClusterName        string
	SnapshotClientName string
	SnapshotKeyring    string
	CloneTimeout       time.Duration
	DebugMode          bool
	MountPath          string
	Servers            []string
	secretCache        map[string]string
	mnt                Mounter
	dir                DirectoryMaker
	ceph               CephCLI
	*bolt.DB
	sync.RWMutex
}

type Mounter interface {
	Mount(source string, target string, fstype string, data string) error
	Unmount(target string) error
	IsMounted(target string) (bool, error)
}

type DirectoryMaker interface {
	IsDir(dir string) bool
	MakeDir(dir string, mode os.FileMode) error
	MakeTempDir() (string, error)
}

const (
	defaultConfigPath  = "/etc/ceph/"
	defaultClientName  = "admin"
	defaultClusterName = "ceph"
)

var bucket = []byte("volumes")

// Create will create a new volume
func (d Driver) Create(req *plugin.CreateRequest) error {
	d.Lock()
	defer d.Unlock()

	if d.DebugMode {
		log.Printf("Received the following create request: %+v\n", req)
	}

	v := Volume{
		ClientName:  d.ClientName,
		MountPoint:  "",
		CreatedAt:   time.Now().Format(time.RFC3339),
		Status:      nil,
		Servers:     d.Servers,
		ClusterName: d.ClusterName,
		ConfigPath:  d.ConfigPath,
		Keyring:     fmt.Sprintf("%s/%s.client.%s.keyring", strings.TrimRight(d.ConfigPath, "/"), d.ClusterName, d.ClientName),
		CreateMount:  false,
		CloneTimeout: d.CloneTimeout,
		Connections:  0,
		RemotePath:   req.Name,
	}

	snapshotROSet := false
	for key, val := range req.Options {
		switch key {
		case "client_name":
			v.ClientName = val
			v.Keyring = fmt.Sprintf("%s/%s.client.%s.keyring", strings.TrimRight(d.ConfigPath, "/"), v.ClusterName, val)
		case "cluster_name":
			v.ClusterName = val
			v.Keyring = fmt.Sprintf("%s/%s.client.%s.keyring", strings.TrimRight(d.ConfigPath, "/"), val, v.ClientName)
		case "keyring":
			if path.IsAbs(val) {
				v.Keyring = val
			} else {
				v.Keyring = fmt.Sprintf("%s/%s", strings.TrimRight(d.ConfigPath, "/"), val)
			}
		case "mount_opts":
			v.MountOpts = val
		case "remote_path":
			v.RemotePath = val
		case "subfolder":
			subfolder, err := sanitizeSubfolder(val)
			if err != nil {
				return err
			}
			v.Subfolder = subfolder
		case "create_mount":
			cmnt, err := strconv.ParseBool(val)
			if err != nil {
				fmt.Println("Invalid boolean string:", err)
				return nil
			}
			v.CreateMount = cmnt
		case "servers":
			v.Servers = strings.Split(val, ",")
		case "snapshot_mode":
			mode := strings.ToLower(strings.TrimSpace(val))
			switch mode {
			case snapshotModeNone, snapshotModeSnap, snapshotModeClone:
				v.SnapshotMode = mode
			default:
				return fmt.Errorf("invalid snapshot_mode %q: must be 'snap', 'clone', or empty", val)
			}
		case "snapshot_ro":
			ro, err := strconv.ParseBool(val)
			if err != nil {
				return fmt.Errorf("invalid snapshot_ro boolean %q: %s", val, err)
			}
			v.SnapshotRO = ro
			snapshotROSet = true
		case "ceph_fs":
			v.CephFS = strings.TrimSpace(val)
		case "subvolume_group":
			v.SubvolumeGroup = strings.TrimSpace(val)
		case "subvolume_name":
			v.SubvolumeName = strings.TrimSpace(val)
		case "clone_timeout":
			timeout, err := parseCloneTimeout(val)
			if err != nil {
				return err
			}
			if timeout > 0 {
				v.CloneTimeout = timeout
			} else {
				v.CloneTimeout = d.CloneTimeout
			}
		}
	}

	if v.SnapshotMode != snapshotModeNone {
		if !snapshotROSet || v.SnapshotMode == snapshotModeSnap {
			v.SnapshotRO = true
		}

		parsedGroup, parsedSubvol := parseSubvolumeFromPath(v.RemotePath)
		if v.SubvolumeGroup == "" {
			v.SubvolumeGroup = parsedGroup
		}
		if v.SubvolumeName == "" {
			v.SubvolumeName = parsedSubvol
		}
		if v.CephFS == "" {
			v.CephFS = extractMDSNamespace(v.MountOpts)
		}

		if v.CephFS == "" {
			return fmt.Errorf("ceph_fs (or mds_namespace in mount_opts) is required when snapshot_mode is enabled")
		}
		if v.SubvolumeName == "" {
			return fmt.Errorf("subvolume_name (or a /volumes/<group>/<subvol>/... remote_path) is required when snapshot_mode is enabled")
		}
	}

	if d.DebugMode {
		log.Printf("Creating the following volume: %+v\n", v)
	}

	err := d.saveVol(req.Name, v)
	if err != nil {
		return fmt.Errorf("could not write to db: %s", err)
	}

	return nil
}

// List will list all of the created volumes
func (d Driver) List() (*plugin.ListResponse, error) {
	d.RLock()
	defer d.RUnlock()

	var vols []*plugin.Volume
	vols = make([]*plugin.Volume, 0)

	err := d.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		return b.ForEach(func(k, v []byte) error {
			vol, err := unserialize(v)
			if err != nil {
				return err
			}

			vols = append(vols, &plugin.Volume{
				Name:       string(k),
				Mountpoint: vol.MountPoint,
				CreatedAt:  vol.CreatedAt,
				Status:     vol.Status,
			})

			return nil
		})
	})

	if err != nil {
		return nil, fmt.Errorf("could not read from db: %s", err)
	}

	return &plugin.ListResponse{
		Volumes: vols,
	}, nil
}

// Get will return a single volume
func (d Driver) Get(req *plugin.GetRequest) (*plugin.GetResponse, error) {
	d.RLock()
	defer d.RUnlock()

	if d.DebugMode {
		log.Printf("Received the following get request: %+v\n", req)
	}

	vol, err := d.fetchVol(req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not read from db: %s", err)
	}

	return &plugin.GetResponse{
		Volume: &plugin.Volume{
			Name:       req.Name,
			Mountpoint: vol.MountPoint,
			CreatedAt:  vol.CreatedAt,
			Status:     vol.Status,
		},
	}, nil
}

// Remove will remove the volume
func (d Driver) Remove(req *plugin.RemoveRequest) error {
	d.Lock()
	defer d.Unlock()

	if d.DebugMode {
		log.Printf("Received the following remove request: %+v\n", req)
	}

	vol, err := d.fetchVol(req.Name)
	if err != nil {
		return fmt.Errorf("could not read from db: %s", err)
	}

	if d.DebugMode {
		log.Printf("Volume to remove: %+v\n", vol)
	}

	if vol.Connections > 0 && vol.MountPoint != "" {
		mounted, err := d.mnt.IsMounted(vol.MountPoint)
		if err != nil {
			return fmt.Errorf("could not check mount status: %s", err)
		}
		if mounted {
			return fmt.Errorf("volume is still mounted")
		}
	}

	if vol.CloneName != "" || vol.SnapshotName != "" {
		if err := d.cleanupSnapshotAndClone(vol); err != nil && d.DebugMode {
			log.Printf("Warning: could not clean up snapshot/clone during remove for %s: %s\n", req.Name, err)
		}
	}

	err = d.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		return b.Delete([]byte(req.Name))
	})

	if err != nil {
		return fmt.Errorf("could not update db: %s", err)
	}

	return nil
}

// Path will return the path to the volume
func (d Driver) Path(req *plugin.PathRequest) (*plugin.PathResponse, error) {
	d.RLock()
	defer d.RUnlock()

	if d.DebugMode {
		log.Printf("Received the following path request: %+v\n", req)
	}

	vol, err := d.fetchVol(req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not read from db: %s", err)
	}

	return &plugin.PathResponse{Mountpoint: vol.MountPoint}, nil
}

// Mount will mount the volume
func (d Driver) Mount(req *plugin.MountRequest) (*plugin.MountResponse, error) {
	d.Lock()
	defer d.Unlock()

	if d.DebugMode {
		log.Printf("Received the following mount request: %+v\n", req)
	}

	vol, err := d.fetchVol(req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not read from db: %s", err)
	}

	if d.DebugMode {
		log.Printf("Volume to mount: %+v\n", vol)
	}

	if err = d.mountVolume(vol, req.ID); err != nil {
		return nil, fmt.Errorf("could not mount the vol: %s", err)
	}

	if d.DebugMode {
		log.Printf("Volume after mounting: %+v\n", vol)
	}

	if err = d.saveVol(req.Name, *vol); err != nil {
		return nil, fmt.Errorf("could not update db: %s", err)
	}

	return &plugin.MountResponse{
		Mountpoint: vol.MountPoint,
	}, nil
}

// Unmount will unmount the volume
func (d Driver) Unmount(req *plugin.UnmountRequest) error {
	d.Lock()
	defer d.Unlock()

	if d.DebugMode {
		log.Printf("Received the following unmount request: %+v\n", req)
	}

	vol, err := d.fetchVol(req.Name)
	if err != nil {
		return fmt.Errorf("could not read from db: %s", err)
	}

	if d.DebugMode {
		log.Printf("Volume to unmount: %+v\n", vol)
	}

	if err = d.unmountVolume(vol); err != nil {
		return fmt.Errorf("could not unmount vol: %s", err)
	}

	if d.DebugMode {
		log.Printf("Volume after unmounting: %+v\n", vol)
	}

	if err = d.saveVol(req.Name, *vol); err != nil {
		return fmt.Errorf("could not update db: %s", err)
	}

	return nil
}

// Capabilities will return the capabilities of the driver
func (d Driver) Capabilities() *plugin.CapabilitiesResponse {
	return &plugin.CapabilitiesResponse{
		Capabilities: plugin.Capability{
			Scope: "local",
		},
	}
}

func (d Driver) fetchVol(name string) (*Volume, error) {
	var vol *Volume
	err := d.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		v := b.Get([]byte(name))

		if v == nil {
			return fmt.Errorf("no volume named %s found", name)
		}

		var err error
		vol, err = unserialize(v)
		return err
	})

	return vol, err
}

func (d Driver) saveVol(name string, vol Volume) error {
	enc, err := serialize(vol)
	if err != nil {
		return fmt.Errorf("could not serialize volume: %s", err)
	}

	return d.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		return b.Put([]byte(name), enc)
	})
}

func sanitizeSubfolder(val string) (string, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "", nil
	}

	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("invalid subfolder %q: path traversal is not allowed", val)
		}
	}

	cleaned := strings.Trim(path.Clean("/"+trimmed), "/")
	if cleaned == "" || cleaned == "." {
		return "", nil
	}

	return cleaned, nil
}

func (d Driver) snapshotAuth(v Volume) (string, string) {
	client := d.SnapshotClientName
	keyring := d.SnapshotKeyring
	if client == "" {
		client = v.ClientName
		if keyring == "" {
			keyring = v.Keyring
		}
	} else if keyring == "" {
		cfgPath := v.ConfigPath
		if cfgPath == "" {
			cfgPath = d.ConfigPath
		}
		cluster := v.ClusterName
		if cluster == "" {
			cluster = d.ClusterName
		}
		keyring = fmt.Sprintf("%s/%s.client.%s.keyring", strings.TrimRight(cfgPath, "/"), cluster, client)
	}
	return client, keyring
}

func hasMountOpt(opts, target string) bool {
	for _, o := range strings.Split(opts, ",") {
		if strings.TrimSpace(o) == target {
			return true
		}
	}
	return false
}

func sanitizeSnapID(mnt string) string {
	var b strings.Builder
	for _, r := range mnt {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
			if b.Len() >= 12 {
				break
			}
		}
	}
	if b.Len() == 0 {
		return "vol"
	}
	return b.String()
}

func (d Driver) mountVolume(v *Volume, mnt string) error {
	var mountPoint string
	var err error

	if v.Connections > 0 {
		v.Connections++
		return nil
	}

	if v.SnapshotMode != snapshotModeNone {
		return d.mountSnapshotVolume(v, mnt)
	}

	effectiveRemotePath := v.RemotePath
	if v.Subfolder != "" {
		effectiveRemotePath = path.Join("/", v.RemotePath, v.Subfolder)
	}

	needTempMount := (effectiveRemotePath != "" && effectiveRemotePath != "/") || v.Subfolder != ""
	if needTempMount {
		mountPoint, err = d.dir.MakeTempDir()
		if err != nil {
			return fmt.Errorf("error creating temporary mountpoint: %s", err)
		}

		defer os.RemoveAll(mountPoint)
	} else {
		mountPoint = path.Join(d.MountPath, mnt)
		if err := d.dir.MakeDir(mountPoint, 0755); err != nil {
			return fmt.Errorf("error creating mountpoint %s: %s", mountPoint, err)
		}
	}

	secret, err := d.secret(*v)
	if err != nil {
		return fmt.Errorf("error loading secret: %s", err)
	}

	opts := "name=" + v.ClientName + ",secret=" + secret
	if v.MountOpts != "" {
		opts = opts + "," + v.MountOpts
	}

	if v.CreateMount {
		connStr := CephConnStr(v.Servers, "/")
		if err = d.mnt.Mount(connStr, mountPoint, "ceph", opts); err != nil {
			return fmt.Errorf("error mounting source %s to target %s: %s", connStr, mountPoint, err)
		}
	}
	if needTempMount {
		if v.CreateMount {
			desiredMount := path.Join(mountPoint, effectiveRemotePath)
			if !d.dir.IsDir(desiredMount) {
				if err := d.dir.MakeDir(desiredMount, 0755); err != nil {
					return fmt.Errorf("unable to make remote mount: %s", err)
				}
			}
			if err = d.mnt.Unmount(mountPoint); err != nil {
				return fmt.Errorf("failed unmounting volume: %s", err)
			}
		} else if v.Subfolder != "" {
			baseConnStr := CephConnStr(v.Servers, v.RemotePath)
			if err = d.mnt.Mount(baseConnStr, mountPoint, "ceph", opts); err != nil {
				return fmt.Errorf("error mounting source %s to target %s: %s", baseConnStr, mountPoint, err)
			}
			desiredSubdir := path.Join(mountPoint, v.Subfolder)
			if !d.dir.IsDir(desiredSubdir) {
				if err := d.dir.MakeDir(desiredSubdir, 0755); err != nil {
					_ = d.mnt.Unmount(mountPoint)
					return fmt.Errorf("unable to make subfolder: %s", err)
				}
			}
			if err = d.mnt.Unmount(mountPoint); err != nil {
				return fmt.Errorf("failed unmounting temporary volume: %s", err)
			}
		} else {
			desiredMount := path.Join(mountPoint, v.RemotePath)
			if !d.dir.IsDir(desiredMount) {
				if err := d.dir.MakeDir(desiredMount, 0755); err != nil {
					return fmt.Errorf("unable to make remote mount: %s", err)
				}
			}
		}

		connStr := CephConnStr(v.Servers, effectiveRemotePath)
		mountPoint = path.Join(d.MountPath, mnt)
		if err := d.dir.MakeDir(mountPoint, 0755); err != nil {
			return fmt.Errorf("error creating mountpoint %s: %s", mountPoint, err)
		}

		if err = d.mnt.Mount(connStr, mountPoint, "ceph", opts); err != nil {
			return fmt.Errorf("error mounting source %s to target %s: %s", connStr, mountPoint, err)
		}
	}

	v.Connections++
	v.MountPoint = mountPoint
	return nil
}

func (d Driver) mountSnapshotVolume(v *Volume, mnt string) error {
	if d.ceph == nil {
		return fmt.Errorf("ceph CLI is not configured")
	}

	secret, err := d.secret(*v)
	if err != nil {
		return fmt.Errorf("error loading secret: %s", err)
	}

	opts := "name=" + v.ClientName + ",secret=" + secret
	if v.MountOpts != "" {
		opts = opts + "," + v.MountOpts
	}
	if (v.SnapshotRO || v.SnapshotMode == snapshotModeSnap) && !hasMountOpt(opts, "ro") {
		opts = opts + ",ro"
	}

	snapClient, snapKeyring := d.snapshotAuth(*v)
	ts := strconv.FormatInt(time.Now().UnixNano(), 10)
	idPrefix := sanitizeSnapID(mnt)
	snapName := fmt.Sprintf("docker-snap-%s-%s", idPrefix, ts)

	if err := d.ceph.CreateSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName); err != nil {
		return fmt.Errorf("error creating snapshot %s: %s", snapName, err)
	}

	var targetCephPath string
	var cloneName string

	if v.SnapshotMode == snapshotModeSnap {
		targetCephPath = path.Join("/", v.RemotePath, ".snap", snapName)
		if v.Subfolder != "" {
			targetCephPath = path.Join(targetCephPath, v.Subfolder)
		}
	} else {
		cloneName = fmt.Sprintf("docker-clone-%s-%s", idPrefix, ts)
		if err := d.ceph.CloneSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName, cloneName, v.SubvolumeGroup); err != nil {
			_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
			return fmt.Errorf("error cloning snapshot %s: %s", snapName, err)
		}

		cloneTimeout := v.CloneTimeout
		if cloneTimeout <= 0 {
			cloneTimeout = d.CloneTimeout
		}
		if cloneTimeout <= 0 {
			cloneTimeout = defaultCloneTimeout
		}
		if err := d.ceph.WaitCloneComplete(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup, cloneTimeout); err != nil {
			_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
			_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
			return fmt.Errorf("error waiting for clone %s: %s", cloneName, err)
		}

		clonePath, err := d.ceph.GetSubvolumePath(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
		if err != nil {
			_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
			_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
			return fmt.Errorf("error getting clone path for %s: %s", cloneName, err)
		}

		targetCephPath = clonePath
		if v.Subfolder != "" {
			targetCephPath = path.Join("/", clonePath, v.Subfolder)
			if !v.SnapshotRO {
				tmpDir, err := d.dir.MakeTempDir()
				if err != nil {
					_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
					_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
					return fmt.Errorf("error creating temporary mountpoint: %s", err)
				}
				defer os.RemoveAll(tmpDir)

				baseConnStr := CephConnStr(v.Servers, clonePath)
				if err := d.mnt.Mount(baseConnStr, tmpDir, "ceph", opts); err != nil {
					_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
					_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
					return fmt.Errorf("error mounting clone %s to target %s: %s", baseConnStr, tmpDir, err)
				}
				desiredSubdir := path.Join(tmpDir, v.Subfolder)
				if !d.dir.IsDir(desiredSubdir) {
					if err := d.dir.MakeDir(desiredSubdir, 0755); err != nil {
						_ = d.mnt.Unmount(tmpDir)
						_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
						_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
						return fmt.Errorf("unable to make subfolder in clone: %s", err)
					}
				}
				if err := d.mnt.Unmount(tmpDir); err != nil {
					_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
					_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
					return fmt.Errorf("failed unmounting temporary clone mount: %s", err)
				}
			}
		}
	}

	mountPoint := path.Join(d.MountPath, mnt)
	if err := d.dir.MakeDir(mountPoint, 0755); err != nil {
		if cloneName != "" {
			_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
		}
		_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
		return fmt.Errorf("error creating mountpoint %s: %s", mountPoint, err)
	}

	connStr := CephConnStr(v.Servers, targetCephPath)
	if err := d.mnt.Mount(connStr, mountPoint, "ceph", opts); err != nil {
		if cloneName != "" {
			_ = d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, cloneName, v.SubvolumeGroup)
		}
		_ = d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, snapName)
		return fmt.Errorf("error mounting source %s to target %s: %s", connStr, mountPoint, err)
	}

	v.SnapshotName = snapName
	v.CloneName = cloneName
	v.Connections++
	v.MountPoint = mountPoint
	return nil
}

func (d Driver) cleanupSnapshotAndClone(v *Volume) error {
	if d.ceph == nil {
		return nil
	}
	snapClient, snapKeyring := d.snapshotAuth(*v)
	if v.CloneName != "" {
		if err := d.ceph.DeleteSubvolume(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.CloneName, v.SubvolumeGroup); err != nil {
			return fmt.Errorf("failed deleting clone %s: %s", v.CloneName, err)
		}
		v.CloneName = ""
	}
	if v.SnapshotName != "" {
		if err := d.ceph.DeleteSnapshot(v.ClusterName, snapClient, snapKeyring, v.CephFS, v.SubvolumeName, v.SubvolumeGroup, v.SnapshotName); err != nil {
			return fmt.Errorf("failed deleting snapshot %s: %s", v.SnapshotName, err)
		}
		v.SnapshotName = ""
	}
	return nil
}

func (d Driver) unmountVolume(v *Volume) error {
	if v.MountPoint == "" {
		return fmt.Errorf("volume is not mounted")
	}

	v.Connections--
	if v.Connections <= 0 {
		mounted, err := d.mnt.IsMounted(v.MountPoint)
		if err != nil {
			return fmt.Errorf("could not check mount status: %s", err)
		}

		if mounted {
			if err := d.mnt.Unmount(v.MountPoint); err != nil {
				return fmt.Errorf("failed unmounting volume: %s", err)
			}
		}

		if v.CloneName != "" || v.SnapshotName != "" {
			if err := d.cleanupSnapshotAndClone(v); err != nil {
				return err
			}
		}

		v.MountPoint = ""
		v.Connections = 0
	}

	return nil
}

func (d Driver) reconcileMounts() error {
	return d.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		if b == nil {
			return nil
		}

		stale := make(map[string][]byte)
		err := b.ForEach(func(k, v []byte) error {
			vol, err := unserialize(v)
			if err != nil {
				return err
			}

			if vol.MountPoint == "" && vol.Connections == 0 {
				return nil
			}

			mounted := false
			if vol.MountPoint != "" {
				mounted, err = d.mnt.IsMounted(vol.MountPoint)
				if err != nil {
					log.Printf("Warning: could not check mount status for %s (%s): %s", string(k), vol.MountPoint, err)
					return nil
				}
			}

			if !mounted {
				if d.DebugMode {
					log.Printf("Clearing stale mount state for volume %s (was %s, connections=%d)\n", string(k), vol.MountPoint, vol.Connections)
				}
				if vol.CloneName != "" || vol.SnapshotName != "" {
					if err := d.cleanupSnapshotAndClone(vol); err != nil {
						log.Printf("Warning: could not clean up stale snapshot/clone for %s: %s", string(k), err)
					}
				}
				vol.MountPoint = ""
				vol.Connections = 0
				enc, err := serialize(*vol)
				if err != nil {
					return err
				}
				stale[string(k)] = enc
			}

			return nil
		})
		if err != nil {
			return err
		}

		for name, enc := range stale {
			if err := b.Put([]byte(name), enc); err != nil {
				return err
			}
		}

		return nil
	})
}

func (d Driver) secret(v Volume) (string, error) {
	if secret, ok := d.secretCache[v.ClientName]; ok {
		return secret, nil
	}

	cnf, err := ini.Load(v.Keyring)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("keyring not found: %s", v.Keyring)
		}
		return "", fmt.Errorf("could not open keyring %s", v.Keyring)
	}

	sec, err := cnf.GetSection("client." + v.ClientName)
	if err != nil {
		return "", fmt.Errorf("keyring did not contain client details for %s", v.ClientName)
	}

	if !sec.HasKey("key") {
		return "", fmt.Errorf("keyring did not contain key for %s", v.ClientName)
	}

	if d.secretCache == nil {
		d.secretCache = make(map[string]string)
	}

	secret := sec.Key("key").String()
	d.secretCache[v.ClientName] = secret

	return secret, nil
}

func parseCloneTimeout(val string) (time.Duration, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return 0, nil
	}

	if secs, err := strconv.Atoi(trimmed); err == nil {
		if secs <= 0 {
			return 0, fmt.Errorf("invalid clone_timeout %q: must be greater than 0", val)
		}
		return time.Duration(secs) * time.Second, nil
	}

	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("invalid clone_timeout %q: %s", val, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid clone_timeout %q: must be greater than 0", val)
	}
	return d, nil
}

func NewDriver(db *bolt.DB) Driver {
	err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bucket)
		return err
	})

	if err != nil {
		log.Fatalf("Could not create bucket: %s", err)
	}

	srv := EnvOrDefault("SERVERS", "localhost")
	servers := strings.Split(srv, ",")

	cloneTimeout := defaultCloneTimeout
	if rawTimeout := EnvOrDefault("CLONE_TIMEOUT", ""); rawTimeout != "" {
		if parsed, err := parseCloneTimeout(rawTimeout); err != nil {
			log.Printf("Warning: invalid CLONE_TIMEOUT %q (%s), using default %s", rawTimeout, err, defaultCloneTimeout)
		} else if parsed > 0 {
			cloneTimeout = parsed
		}
	}

	driver := Driver{
		ConfigPath:         defaultConfigPath,
		ClientName:         EnvOrDefault("CLIENT_NAME", defaultClientName),
		ClusterName:        EnvOrDefault("CLUSTER_NAME", defaultClusterName),
		SnapshotClientName: EnvOrDefault("SNAPSHOT_CLIENT_NAME", ""),
		SnapshotKeyring:    EnvOrDefault("SNAPSHOT_KEYRING", ""),
		CloneTimeout:       cloneTimeout,
		DebugMode:          EnvOrDefaultBool("DEBUG_MODE", false),
		MountPath:          EnvOrDefault("VOLUME_MOUNT_ROOT", plugin.DefaultDockerRootDirectory),
		Servers:            servers,
		mnt:                fsMounter{},
		dir:                osDirectoryMaker{},
		ceph:               execCephCLI{},
		DB:                 db,
	}

	if err := driver.reconcileMounts(); err != nil {
		log.Printf("Warning: could not reconcile mounts on startup: %s", err)
	}

	return driver
}
