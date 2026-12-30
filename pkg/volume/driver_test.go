package volume

import (
	"errors"
	"fmt"
	"github.com/boltdb/bolt"
	plugin "github.com/docker/go-plugins-helpers/volume"
	"io/ioutil"
	"log"
	"os"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func Test_newDriver(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)

	tests := []struct {
		name string
		envs []string
		want *Driver
	}{
		{"default", []string{}, &Driver{
			ConfigPath:  defaultConfigPath,
			ClientName:  defaultClientName,
			ClusterName: defaultClusterName,
			Servers:     []string{"localhost"},
			DB:          db,
			RWMutex:     sync.RWMutex{},
		}},
		{"server set", []string{"SERVERS=ceph1"}, &Driver{
			ConfigPath:  defaultConfigPath,
			ClientName:  defaultClientName,
			ClusterName: defaultClusterName,
			Servers:     []string{"ceph1"},
			DB:          db,
			RWMutex:     sync.RWMutex{},
		}},
		{"servers set", []string{"SERVERS=ceph1,ceph2,ceph3"}, &Driver{
			ConfigPath:  defaultConfigPath,
			ClientName:  defaultClientName,
			ClusterName: defaultClusterName,
			Servers:     []string{"ceph1", "ceph2", "ceph3"},
			DB:          db,
			RWMutex:     sync.RWMutex{},
		}},
	}

	for _, tt := range tests {
		func() {
			defer os.Clearenv()
			for _, env := range tt.envs {
				prts := strings.SplitN(env, "=", 2)
				if err := os.Setenv(prts[0], prts[1]); err != nil {
					log.Fatalf("Unable to set environment variables")
				}
			}

			got := NewDriver(db)
			if got.ClusterName != tt.want.ClusterName {
				t.Errorf("newDriver().clusterName = %v, want %v", got.ClusterName, tt.want.ClusterName)
			}

			if got.ClientName != tt.want.ClientName {
				t.Errorf("newDriver().clientName = %v, want %v", got.ClientName, tt.want.ClientName)
			}

			if got.ConfigPath != tt.want.ConfigPath {
				t.Errorf("newDriver().configPath = %v, want %v", got.ConfigPath, tt.want.ConfigPath)
			}

			if !reflect.DeepEqual(got.Servers, tt.want.Servers) {
				t.Errorf("newDriver().servers = %v, want %v", got.Servers, tt.want.Servers)
			}

			if !reflect.DeepEqual(got.DB, tt.want.DB) {
				t.Errorf("newDriver().DB = %v, want %v", got.DB, tt.want.DB)
			}
		}()
	}
}

func TestDriver_Capabilities(t *testing.T) {
	d := Driver{}
	got := d.Capabilities()
	want := &plugin.CapabilitiesResponse{Capabilities: plugin.Capability{Scope: "local"}}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("Capabilities() = %v, want %v", got, want)
	}
}

func TestDriver_Create(t *testing.T) {
	type fields struct {
		configPath  string
		clientName  string
		clusterName string
		servers     []string
		DB          *bolt.DB
		RWMutex     sync.RWMutex
	}
	type args struct {
		req *plugin.CreateRequest
	}
	drv := fields{
		configPath:  defaultConfigPath,
		clientName:  defaultClientName,
		clusterName: defaultClusterName,
		servers:     []string{"localhost"},
		DB:          genMockDb(),
		RWMutex:     sync.RWMutex{},
	}
	defer must(drv.DB.Close)
	tests := []struct {
		name    string
		fields  fields
		args    args
		wantErr bool
		want    *Volume
	}{
		{"valid", drv, args{&plugin.CreateRequest{Name: "test.1"}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.1",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with client_name", drv, args{&plugin.CreateRequest{Name: "test.2", Options: map[string]string{"client_name": "user"}}}, false, &Volume{
			ClientName:  "user",
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.2",
			Keyring:     "/etc/ceph/ceph.client.user.keyring",
		}},
		{"with mount_opts", drv, args{&plugin.CreateRequest{Name: "test.3", Options: map[string]string{"mount_opts": "name=user,secret=abc"}}}, false, &Volume{
			ClientName:  defaultClientName,
			MountOpts:   "name=user,secret=abc",
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.3",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with remote_path", drv, args{&plugin.CreateRequest{Name: "test.4", Options: map[string]string{"remote_path": "/data/mnt"}}}, false, &Volume{
			ClientName:  defaultClientName,
			RemotePath:  "/data/mnt",
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with servers", drv, args{&plugin.CreateRequest{Name: "test.5", Options: map[string]string{"servers": "monitor1:6798,monitor2:6798"}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"monitor1:6798", "monitor2:6798"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.5",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"duplicate name", drv, args{&plugin.CreateRequest{Name: "test.1"}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.1",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with keyring", drv, args{&plugin.CreateRequest{Name: "test.6", Options: map[string]string{"keyring": "/etc/ceph/test.keyring"}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.6",
			Keyring:     "/etc/ceph/test.keyring",
		}},
		{"with keyring name only", drv, args{&plugin.CreateRequest{Name: "test.7", Options: map[string]string{"keyring": "test.keyring"}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.7",
			Keyring:     "/etc/ceph/test.keyring",
		}},
		{"with cluster_name", drv, args{&plugin.CreateRequest{Name: "test.8", Options: map[string]string{"cluster_name": "dev"}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: "dev",
			ConfigPath:  defaultConfigPath,
			RemotePath:  "test.8",
			Keyring:     "/etc/ceph/dev.client.admin.keyring",
		}},
		{"with subfolder", drv, args{&plugin.CreateRequest{Name: "test.9", Options: map[string]string{"remote_path": "/volumes/group/vol", "subfolder": "app/data"}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "/volumes/group/vol",
			Subfolder:   "app/data",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with subfolder slashes", drv, args{&plugin.CreateRequest{Name: "test.10", Options: map[string]string{"remote_path": "/volumes/group/vol", "subfolder": "/app/data/"}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "/volumes/group/vol",
			Subfolder:   "app/data",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with blank subfolder", drv, args{&plugin.CreateRequest{Name: "test.11", Options: map[string]string{"remote_path": "/volumes/group/vol", "subfolder": ""}}}, false, &Volume{
			ClientName:  defaultClientName,
			Servers:     []string{"localhost"},
			ClusterName: defaultClusterName,
			ConfigPath:  defaultConfigPath,
			RemotePath:  "/volumes/group/vol",
			Subfolder:   "",
			Keyring:     "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with invalid subfolder traversal", drv, args{&plugin.CreateRequest{Name: "test.12", Options: map[string]string{"remote_path": "/volumes/group/vol", "subfolder": "../secret"}}}, true, nil},
		{"with snapshot_mode snap", drv, args{&plugin.CreateRequest{Name: "test.13", Options: map[string]string{
			"remote_path":   "/volumes/mygroup/myvol/uuid-123",
			"mount_opts":    "mds_namespace=ceph_fs",
			"snapshot_mode": "snap",
		}}}, false, &Volume{
			ClientName:     defaultClientName,
			Servers:        []string{"localhost"},
			ClusterName:    defaultClusterName,
			ConfigPath:     defaultConfigPath,
			RemotePath:     "/volumes/mygroup/myvol/uuid-123",
			MountOpts:      "mds_namespace=ceph_fs",
			Keyring:        "/etc/ceph/ceph.client.admin.keyring",
			SnapshotMode:   "snap",
			SnapshotRO:     true,
			CephFS:         "ceph_fs",
			SubvolumeGroup: "mygroup",
			SubvolumeName:  "myvol",
		}},
		{"with snapshot_mode clone writable", drv, args{&plugin.CreateRequest{Name: "test.14", Options: map[string]string{
			"remote_path":   "/volumes/_nogroup/myvol/uuid-456",
			"ceph_fs":       "cephfs",
			"snapshot_mode": "clone",
			"snapshot_ro":   "false",
		}}}, false, &Volume{
			ClientName:     defaultClientName,
			Servers:        []string{"localhost"},
			ClusterName:    defaultClusterName,
			ConfigPath:     defaultConfigPath,
			RemotePath:     "/volumes/_nogroup/myvol/uuid-456",
			Keyring:        "/etc/ceph/ceph.client.admin.keyring",
			SnapshotMode:   "clone",
			SnapshotRO:     false,
			CephFS:         "cephfs",
			SubvolumeGroup: "",
			SubvolumeName:  "myvol",
		}},
		{"invalid snapshot_mode", drv, args{&plugin.CreateRequest{Name: "test.15", Options: map[string]string{"snapshot_mode": "bogus"}}}, true, nil},
		{"snapshot_mode missing ceph_fs", drv, args{&plugin.CreateRequest{Name: "test.16", Options: map[string]string{"snapshot_mode": "snap", "remote_path": "/volumes/g/v/uuid"}}}, true, nil},
		{"snapshot_mode missing subvolume", drv, args{&plugin.CreateRequest{Name: "test.17", Options: map[string]string{"snapshot_mode": "clone", "ceph_fs": "cephfs"}}}, true, nil},
		{"with clone_timeout duration", drv, args{&plugin.CreateRequest{Name: "test.18", Options: map[string]string{"clone_timeout": "5m"}}}, false, &Volume{
			ClientName:   defaultClientName,
			Servers:      []string{"localhost"},
			ClusterName:  defaultClusterName,
			ConfigPath:   defaultConfigPath,
			RemotePath:   "test.18",
			CloneTimeout: 5 * time.Minute,
			Keyring:      "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with clone_timeout integer seconds", drv, args{&plugin.CreateRequest{Name: "test.19", Options: map[string]string{"clone_timeout": "120"}}}, false, &Volume{
			ClientName:   defaultClientName,
			Servers:      []string{"localhost"},
			ClusterName:  defaultClusterName,
			ConfigPath:   defaultConfigPath,
			RemotePath:   "test.19",
			CloneTimeout: 120 * time.Second,
			Keyring:      "/etc/ceph/ceph.client.admin.keyring",
		}},
		{"with invalid clone_timeout", drv, args{&plugin.CreateRequest{Name: "test.20", Options: map[string]string{"clone_timeout": "not-a-duration"}}}, true, nil},
		{"with non-positive clone_timeout", drv, args{&plugin.CreateRequest{Name: "test.21", Options: map[string]string{"clone_timeout": "-5s"}}}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Driver{
				ConfigPath:  tt.fields.configPath,
				ClientName:  tt.fields.clientName,
				ClusterName: tt.fields.clusterName,
				Servers:     tt.fields.servers,
				mnt:         &mockMounter{},
				DB:          tt.fields.DB,
				RWMutex:     tt.fields.RWMutex,
			}
			if err := d.Create(tt.args.req); (err != nil) != tt.wantErr {
				t.Errorf("Create() error = %v, wantErr %v", err, tt.wantErr)
			} else if !tt.wantErr {
				got, err := d.fetchVol(tt.args.req.Name)
				if err != nil {
					t.Errorf("Create() fetchVol: %s", err)
				}

				got.CreatedAt = ""
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("Create() got = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestDriver_Get(t *testing.T) {
	type fields struct {
		configPath  string
		clientName  string
		clusterName string
		servers     []string
		DB          *bolt.DB
		RWMutex     sync.RWMutex
	}
	type args struct {
		req *plugin.GetRequest
	}
	drv := fields{
		configPath:  defaultConfigPath,
		clientName:  defaultClientName,
		clusterName: defaultClusterName,
		servers:     []string{"localhost"},
		DB:          genMockDb(),
		RWMutex:     sync.RWMutex{},
	}
	defer must(drv.DB.Close)
	vols := []Volume{
		{
			MountPoint: "",
			CreatedAt:  "2019-01-01T01:01:01Z",
			Status:     nil,
		},
		{
			MountPoint: "/var/www/app/data",
			CreatedAt:  "2019-02-02T02:02:02Z",
			Status:     nil,
		},
	}
	must(func() error { return prepareMockData(drv.DB, vols) })

	tests := []struct {
		name    string
		fields  fields
		args    args
		want    *plugin.GetResponse
		wantErr bool
	}{
		{"get existing", drv, args{&plugin.GetRequest{Name: "test.1"}}, &plugin.GetResponse{Volume: &plugin.Volume{
			Name:       "test.1",
			Mountpoint: "",
			CreatedAt:  "2019-01-01T01:01:01Z",
			Status:     nil,
		}}, false},
		{"get mounted", drv, args{&plugin.GetRequest{Name: "test.2"}}, &plugin.GetResponse{Volume: &plugin.Volume{
			Name:       "test.2",
			Mountpoint: "/var/www/app/data",
			CreatedAt:  "2019-02-02T02:02:02Z",
			Status:     nil,
		}}, false},
		{"non existing", drv, args{&plugin.GetRequest{Name: "invalid"}}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Driver{
				ConfigPath:  tt.fields.configPath,
				ClientName:  tt.fields.clientName,
				ClusterName: tt.fields.clusterName,
				Servers:     tt.fields.servers,
				mnt:         &mockMounter{},
				DB:          tt.fields.DB,
				RWMutex:     tt.fields.RWMutex,
			}
			got, err := d.Get(tt.args.req)
			if (err != nil) != tt.wantErr {
				t.Errorf("Get() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Get() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDriver_List(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)

	drv := Driver{
		ConfigPath:  defaultConfigPath,
		ClientName:  defaultClientName,
		ClusterName: defaultClusterName,
		Servers:     []string{"localhost"},
		mnt:         &mockMounter{},
		DB:          db,
		RWMutex:     sync.RWMutex{},
	}

	vols := []Volume{
		{
			MountPoint: "",
			CreatedAt:  "2019-01-01T01:01:01Z",
			Status:     nil,
		},
		{
			MountPoint: "/var/www/app/data",
			CreatedAt:  "2019-02-02T02:02:02Z",
			Status:     nil,
		},
	}
	must(func() error { return prepareMockData(db, vols) })

	got, err := drv.List()
	if err != nil {
		t.Errorf("List() error = %v, wanted nil", err)
	}

	want := &plugin.ListResponse{Volumes: []*plugin.Volume{{
		Name:       "test.1",
		Mountpoint: "",
		CreatedAt:  "2019-01-01T01:01:01Z",
		Status:     nil,
	}, {
		Name:       "test.2",
		Mountpoint: "/var/www/app/data",
		CreatedAt:  "2019-02-02T02:02:02Z",
		Status:     nil,
	}}}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("List() got = %v, want %v", got, want)
	}
}

func TestDriver_Mount(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)

	mountRoot, remove := prepareTempDir()
	defer must(remove)

	drv := Driver{
		ConfigPath:  defaultConfigPath,
		ClientName:  defaultClientName,
		ClusterName: defaultClusterName,
		MountPath:   mountRoot,
		Servers:     []string{"localhost"},
		mnt:         &mockMounter{},
		dir:         &osDirectoryMaker{},
		DB:          db,
		RWMutex:     sync.RWMutex{},
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vols := []Volume{
		{
			MountPoint: "",
			CreatedAt:  "2019-01-01T01:01:01Z",
			Status:     nil,
			ClientName: "admin",
			Keyring:    keyring,
		},
		{
			MountPoint: "",
			CreatedAt:  "2019-01-01T01:01:01Z",
			Status:     nil,
			ClientName: "admin",
			Keyring:    keyring,
		},
	}
	must(func() error { return prepareMockData(db, vols) })

	type args struct {
		req  *plugin.MountRequest
		mrsp error
	}
	tests := []struct {
		name    string
		args    args
		want    *plugin.MountResponse
		wantErr bool
	}{
		{"mount volume", args{&plugin.MountRequest{Name: "test.1", ID: "624F80C6-F050-42BF-8B02-387AA892782F"}, nil}, &plugin.MountResponse{Mountpoint: path.Join(mountRoot, "624F80C6-F050-42BF-8B02-387AA892782F")}, false},
		{"mount fail", args{&plugin.MountRequest{Name: "test.2", ID: "624F80C6-F050-42BF-8B02-387AA892782F"}, errors.New("failed mounting")}, nil, true},
		{"volume not found", args{&plugin.MountRequest{Name: "test.3", ID: ""}, nil}, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			drv.mnt = &mockMounter{MountResponse: tt.args.mrsp}

			got, err := drv.Mount(tt.args.req)
			if (err != nil) != tt.wantErr {
				t.Errorf("Mount() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Mount() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDriver_Path(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)
	vols := []Volume{
		{
			MountPoint: "/var/lib/docker-volumes/D4BE6F35-11E8-4735-A330-3BA36B5B9913",
			CreatedAt:  "2019-01-01T01:01:01Z",
			Status:     nil,
		},
		{
			MountPoint: "",
			CreatedAt:  "2019-02-02T02:02:02Z",
			Status:     nil,
		},
	}
	must(func() error { return prepareMockData(db, vols) })

	type args struct {
		req *plugin.PathRequest
	}
	tests := []struct {
		name    string
		args    args
		want    *plugin.PathResponse
		wantErr bool
	}{
		{"mounted", args{&plugin.PathRequest{Name: "test.1"}}, &plugin.PathResponse{Mountpoint: "/var/lib/docker-volumes/D4BE6F35-11E8-4735-A330-3BA36B5B9913"}, false},
		{"not mounted", args{&plugin.PathRequest{Name: "test.2"}}, &plugin.PathResponse{Mountpoint: ""}, false},
		{"non existing", args{&plugin.PathRequest{Name: "test.3"}}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Driver{mnt: &mockMounter{}, DB: db}
			got, err := d.Path(tt.args.req)
			if (err != nil) != tt.wantErr {
				t.Errorf("Path() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Path() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDriver_Remove(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)

	vols := []Volume{
		{
			MountPoint:  "/var/lib/docker-volumes/D4BE6F35-11E8-4735-A330-3BA36B5B9913",
			CreatedAt:   "2019-01-01T01:01:01Z",
			Status:      nil,
			Connections: 1,
		},
		{
			MountPoint:  "",
			CreatedAt:   "2019-02-02T02:02:02Z",
			Status:      nil,
			Connections: 0,
		},
		{
			MountPoint:  "/var/lib/docker-volumes/STALE-MOUNT-ID",
			CreatedAt:   "2019-03-03T03:03:03Z",
			Status:      nil,
			Connections: 1,
		},
	}
	must(func() error { return prepareMockData(db, vols) })

	type args struct {
		req *plugin.RemoveRequest
	}
	tests := []struct {
		name      string
		args      args
		isMounted bool
		wantErr   bool
	}{
		{"mounted", args{&plugin.RemoveRequest{Name: "test.1"}}, true, true},
		{"not mounted", args{&plugin.RemoveRequest{Name: "test.2"}}, false, false},
		{"stale mount", args{&plugin.RemoveRequest{Name: "test.3"}}, false, false},
		{"non existing", args{&plugin.RemoveRequest{Name: "test.4"}}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mnt := &mockMounter{IsMountedResponse: tt.isMounted}
			d := Driver{mnt: mnt, DB: db}
			err := d.Remove(tt.args.req)
			if (err != nil) != tt.wantErr {
				t.Errorf("Remove() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if mnt.receivedCall("Unmount") {
				t.Errorf("Remove() unexpectedly called Unmount")
			}
			if err == nil {
				_ = db.View(func(tx *bolt.Tx) error {
					b := tx.Bucket(bucket)
					d := b.Get([]byte(tt.args.req.Name))
					if d != nil {
						t.Errorf("Remove() did not delete volume")
					}

					return nil
				})
			}
		})
	}
}

func TestDriver_Unmount(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)

	vols := []Volume{
		{
			MountPoint:  "/var/lib/docker-volumes/D4BE6F35-11E8-4735-A330-3BA36B5B9913",
			CreatedAt:   "2019-01-01T01:01:01Z",
			Status:      nil,
			Connections: 1,
		},
		{
			MountPoint:  "/var/lib/docker-volumes/D4BE6F35-11E8-4735-A330-3BA36B5B9913",
			CreatedAt:   "2019-02-02T02:02:02Z",
			Status:      nil,
			Connections: 2,
		},
		{
			MountPoint: "",
			CreatedAt:  "2019-02-02T02:02:02Z",
			Status:     nil,
		},
	}
	must(func() error { return prepareMockData(db, vols) })

	type args struct {
		req *plugin.UnmountRequest
	}
	tests := []struct {
		name     string
		args     args
		umntResp error
		wantErr  bool
	}{
		{"mounted", args{&plugin.UnmountRequest{Name: "test.1"}}, nil, false},
		{"mounted twice", args{&plugin.UnmountRequest{Name: "test.2"}}, nil, false},
		{"non mounted", args{&plugin.UnmountRequest{Name: "test.3"}}, errors.New("not mounted"), true},
		{"non existing", args{&plugin.UnmountRequest{Name: "test.4"}}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Driver{mnt: &mockMounter{IsMountedResponse: true, UnmountResponse: tt.umntResp}, DB: db}
			err := d.Unmount(tt.args.req)
			if (err != nil) != tt.wantErr {
				t.Errorf("Unmount() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if err != nil && !tt.wantErr {
				_ = db.View(func(tx *bolt.Tx) error {
					b := tx.Bucket(bucket)
					data := b.Get([]byte(tt.args.req.Name))
					if data == nil {
						t.Errorf("Unmount() volume is removed")
						return nil
					}
					vol, err := unserialize(data)
					if err != nil {
						t.Errorf("Unmount() volume could not be unserialized")
						return nil
					}

					if vol.MountPoint != "" {
						t.Errorf("Unmount() volume remains mounted")
					}

					return nil
				})
			}
		})
	}
}

func TestDriver_mountVolume(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	drv := Driver{
		ConfigPath:  defaultConfigPath,
		ClientName:  defaultClientName,
		ClusterName: defaultClusterName,
		MountPath:   plugin.DefaultDockerRootDirectory,
		Servers:     []string{"localhost"},
		dir:         &dir,
		mnt:         &mnt,
		DB:          &bolt.DB{},
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName: "admin",
		Keyring:    keyring,
		Servers:    []string{"localhost"},
	}
	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got != nil {
		t.Errorf("mountVolume() error = %s, expected nil", got)
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/", "/var/lib/docker-volumes/B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not call mount with expected args")
		return
	}

	if vol.MountPoint != "/var/lib/docker-volumes/B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F" {
		t.Errorf("mountVolume() did update volume mount point")
		return
	}

	if vol.Connections != 1 {
		t.Errorf("mountVolume() did update volume connections")
		return
	}
}

func TestDriver_mountVolume_alreadyConnected(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}
	vol := &Volume{Connections: 1}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got != nil {
		t.Errorf("mountVolume() error = %s, expected nil", got)
		return
	}

	if mnt.receivedCall("mount") {
		t.Errorf("mountVolume() unexpectedly called mount method")
		return
	}

	if vol.Connections != 2 {
		t.Errorf("mountVolume() did not increase connections on volume")
	}
}

func TestDriver_mountVolume_withRemotePath(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{MakeTempDirResponse: MakeTempDirResponse{"/tmp/docker-plugin-cephfs_mnt", nil}}
	drv := Driver{
		MountPath: plugin.DefaultDockerRootDirectory,
		DB:        &bolt.DB{},
		mnt:       &mnt,
		dir:       &dir,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName: "admin",
		Keyring:    keyring,
		Servers:    []string{"localhost"},
		RemotePath: "/stack/service",
	}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got != nil {
		t.Errorf("mountVolume() error = %s, expected nil", got)
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/", "/tmp/docker-plugin-cephfs_mnt", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not call Mount with expected args")
		return
	}

	if !dir.receivedCallWithArgs("MakeDir", "/tmp/docker-plugin-cephfs_mnt/stack/service", os.FileMode(0755)) {
		t.Errorf("mountVolume() did not call MakeDir with expected args")
		return
	}

	if !mnt.receivedCallWithArgs("Unmount", "/tmp/docker-plugin-cephfs_mnt") {
		t.Errorf("mountVolume() did not call Unmount with expected args")
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/stack/service", "/var/lib/docker-volumes/B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not call Mount with expected args")
	}
}

func TestDriver_mountVolume_withMountOpts(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{MakeTempDirResponse: struct {
		string
		error
	}{"/tmp/docker-plugin-cephfs_mnt", nil}}
	drv := Driver{
		MountPath: plugin.DefaultDockerRootDirectory,
		DB:        &bolt.DB{},
		mnt:       &mnt,
		dir:       &dir,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName: "admin",
		Keyring:    keyring,
		Servers:    []string{"localhost"},
		MountOpts:  "mds_namespace=staging",
	}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got != nil {
		t.Errorf("mountVolume() error = %s, expected nil", got)
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/", "/var/lib/docker-volumes/B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F", "ceph", "name=admin,secret=ABC123,mds_namespace=staging") {
		t.Errorf("mountVolume() did not call Mount with expected args")
		return
	}
}

func TestDriver_mountVolume_tempDirFailure(t *testing.T) {
	want := errors.New("bad permissions")

	mnt := mockMounter{}
	dir := mockDirectoryMaker{MakeTempDirResponse: MakeTempDirResponse{"", want}}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{RemotePath: "Banana"}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got == nil || !strings.Contains(got.Error(), want.Error()) {
		t.Errorf("mountVolume() error = %s, expected %s", got, want)
		return
	}
}

func TestDriver_mountVolume_makeDirFailure(t *testing.T) {
	want := errors.New("file exists")

	mnt := mockMounter{}
	dir := mockDirectoryMaker{MakeDirResponse: want}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got == nil || !strings.Contains(got.Error(), want.Error()) {
		t.Errorf("mountVolume() error = %s, expected %s", got, want)
		return
	}
}

func TestDriver_mountVolume_keyringDoesntExist(t *testing.T) {
	want := errors.New("keyring not found")

	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{Keyring: "/not-a-real-file"}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got == nil || !strings.Contains(got.Error(), want.Error()) {
		t.Errorf("mountVolume() error = %s, expected %s", got, want)
		return
	}
}

func TestDriver_mountVolume_keyringMismatch(t *testing.T) {
	want := errors.New("keyring did not contain client details")

	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	keyring, cleanup := prepareKeyring("[client.user]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{ClientName: "docker", Keyring: keyring}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got == nil || !strings.Contains(got.Error(), want.Error()) {
		t.Errorf("mountVolume() error = %s, expected %s", got, want)
		return
	}
}

func TestDriver_mountVolume_keyringMissingKey(t *testing.T) {
	want := errors.New("keyring did not contain key")

	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	keyring, cleanup := prepareKeyring("[client.user]\nods = 'allow rw'")
	defer must(cleanup)

	vol := &Volume{ClientName: "user", Keyring: keyring}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got == nil || !strings.Contains(got.Error(), want.Error()) {
		t.Errorf("mountVolume() error = %s, expected %s", got, want)
		return
	}
}

func Test_sanitizeSubfolder(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"empty", "", "", false},
		{"whitespace", "   ", "", false},
		{"root slash", "/", "", false},
		{"dot", ".", "", false},
		{"simple", "app", "app", false},
		{"nested", "app/data", "app/data", false},
		{"leading and trailing slashes", "/app/data/", "app/data", false},
		{"dot prefix", "./app/data", "app/data", false},
		{"traversal", "../secret", "", true},
		{"nested traversal", "app/../../secret", "", true},
		{"bare dotdot", "..", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sanitizeSubfolder(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("sanitizeSubfolder(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("sanitizeSubfolder(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestDriver_mountVolume_withSubfolder(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{MakeTempDirResponse: MakeTempDirResponse{"/tmp/docker-plugin-cephfs_mnt", nil}}
	drv := Driver{
		MountPath: plugin.DefaultDockerRootDirectory,
		DB:        &bolt.DB{},
		mnt:       &mnt,
		dir:       &dir,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName: "admin",
		Keyring:    keyring,
		Servers:    []string{"localhost"},
		RemotePath: "/volumes/mygroup/myvolume/uuid",
		Subfolder:  "app/data",
	}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got != nil {
		t.Errorf("mountVolume() error = %s, expected nil", got)
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/volumes/mygroup/myvolume/uuid", "/tmp/docker-plugin-cephfs_mnt", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not mount base remote_path to temp dir")
		return
	}

	if !dir.receivedCallWithArgs("MakeDir", "/tmp/docker-plugin-cephfs_mnt/app/data", os.FileMode(0755)) {
		t.Errorf("mountVolume() did not create subfolder inside temp dir")
		return
	}

	if !mnt.receivedCallWithArgs("Unmount", "/tmp/docker-plugin-cephfs_mnt") {
		t.Errorf("mountVolume() did not unmount temp dir")
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/volumes/mygroup/myvolume/uuid/app/data", "/var/lib/docker-volumes/B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not mount subfolder to target mountpoint")
	}
}

func TestDriver_mountVolume_withSubfolderAndCreateMount(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{MakeTempDirResponse: MakeTempDirResponse{"/tmp/docker-plugin-cephfs_mnt", nil}}
	drv := Driver{
		MountPath: plugin.DefaultDockerRootDirectory,
		DB:        &bolt.DB{},
		mnt:       &mnt,
		dir:       &dir,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName:  "admin",
		Keyring:     keyring,
		Servers:     []string{"localhost"},
		RemotePath:  "/volumes/mygroup/myvolume/uuid",
		Subfolder:   "app/data",
		CreateMount: true,
	}

	got := drv.mountVolume(vol, "B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F")
	if got != nil {
		t.Errorf("mountVolume() error = %s, expected nil", got)
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/", "/tmp/docker-plugin-cephfs_mnt", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not mount root to temp dir")
		return
	}

	if !dir.receivedCallWithArgs("MakeDir", "/tmp/docker-plugin-cephfs_mnt/volumes/mygroup/myvolume/uuid/app/data", os.FileMode(0755)) {
		t.Errorf("mountVolume() did not create full remote_path + subfolder inside temp dir")
		return
	}

	if !mnt.receivedCallWithArgs("Unmount", "/tmp/docker-plugin-cephfs_mnt") {
		t.Errorf("mountVolume() did not unmount temp dir")
		return
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/volumes/mygroup/myvolume/uuid/app/data", "/var/lib/docker-volumes/B1BF0ABD-85A6-4004-A10F-326D8F0C4C6F", "ceph", "name=admin,secret=ABC123") {
		t.Errorf("mountVolume() did not mount subfolder to target mountpoint")
	}
}

func TestDriver_unmountVolume_singleConnection(t *testing.T) {
	mnt := mockMounter{IsMountedResponse: true}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{Connections: 1, MountPoint: "/mnt/test"}

	got := drv.unmountVolume(vol)
	if got != nil {
		t.Errorf("unmountVolume() error = %s, expected nil", got)
		return
	}

	if vol.Connections != 0 {
		t.Errorf("unmountVolume() vol.Connections was not decremented")
		return
	}

	if vol.MountPoint != "" {
		t.Errorf("unmountVolume() vol.MountPoint was not set blank")
		return
	}

	if !mnt.receivedCallWithArgs("Unmount", "/mnt/test") {
		t.Errorf("unmountVolume() did not call Unmount with expected parameters")
	}
}

func TestDriver_unmountVolume_multipleConnections(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{Connections: 2, MountPoint: "/mnt/test"}

	got := drv.unmountVolume(vol)
	if got != nil {
		t.Errorf("unmountVolume() error = %s, expected nil", got)
		return
	}

	if vol.Connections != 1 {
		t.Errorf("unmountVolume() vol.Connections was not decremented")
		return
	}

	if vol.MountPoint != "/mnt/test" {
		t.Errorf("unmountVolume() vol.MountPoint was unexpectedly altered")
		return
	}

	if mnt.receivedCall("Unmount") {
		t.Errorf("unmountVolume() unexpectedly called Unmount")
	}
}

func TestDriver_unmountVolume_failedUnmount(t *testing.T) {
	want := errors.New("file in use")

	mnt := mockMounter{IsMountedResponse: true, UnmountResponse: want}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{Connections: 1, MountPoint: "/mnt/test"}

	got := drv.unmountVolume(vol)
	if got == nil || !strings.Contains(got.Error(), want.Error()) {
		t.Errorf("unmountVolume() error = %s, expected %s", got, want)
	}
}

func TestDriver_unmountVolume_staleMount(t *testing.T) {
	mnt := mockMounter{IsMountedResponse: false}
	dir := mockDirectoryMaker{}
	drv := Driver{DB: &bolt.DB{}, mnt: &mnt, dir: &dir}

	vol := &Volume{Connections: 1, MountPoint: "/mnt/test"}

	got := drv.unmountVolume(vol)
	if got != nil {
		t.Errorf("unmountVolume() error = %s, expected nil", got)
		return
	}

	if vol.Connections != 0 {
		t.Errorf("unmountVolume() vol.Connections was not reset")
		return
	}

	if vol.MountPoint != "" {
		t.Errorf("unmountVolume() vol.MountPoint was not set blank")
		return
	}

	if mnt.receivedCall("Unmount") {
		t.Errorf("unmountVolume() unexpectedly called Unmount")
	}
}

func TestDriver_reconcileMounts(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)

	vols := []Volume{
		{
			MountPoint:  "/var/lib/docker-volumes/STALE-MOUNT",
			CreatedAt:   "2019-01-01T01:01:01Z",
			Connections: 1,
		},
		{
			MountPoint:  "",
			CreatedAt:   "2019-02-02T02:02:02Z",
			Connections: 2,
		},
	}
	must(func() error { return prepareMockData(db, vols) })

	// 1. When IsMounted returns false, both stale entries should be cleared.
	d := Driver{
		mnt: &mockMounter{IsMountedResponse: false},
		DB:  db,
	}
	if err := d.reconcileMounts(); err != nil {
		t.Fatalf("reconcileMounts() error = %v, want nil", err)
	}

	for _, name := range []string{"test.1", "test.2"} {
		got, err := d.fetchVol(name)
		if err != nil {
			t.Fatalf("fetchVol(%s) error = %v", name, err)
		}
		if got.MountPoint != "" || got.Connections != 0 {
			t.Errorf("%s not cleared: got MountPoint=%q Connections=%d", name, got.MountPoint, got.Connections)
		}
	}

	// 2. When IsMounted returns true, an active mount should be preserved.
	must(func() error {
		return prepareMockData(db, []Volume{{
			MountPoint:  "/var/lib/docker-volumes/ACTIVE-MOUNT",
			CreatedAt:   "2019-03-03T03:03:03Z",
			Connections: 1,
		}})
	})

	dActive := Driver{
		mnt: &mockMounter{IsMountedResponse: true},
		DB:  db,
	}
	if err := dActive.reconcileMounts(); err != nil {
		t.Fatalf("reconcileMounts() error = %v, want nil", err)
	}

	got, err := dActive.fetchVol("test.1")
	if err != nil {
		t.Fatalf("fetchVol(test.1) error = %v", err)
	}
	if got.MountPoint != "/var/lib/docker-volumes/ACTIVE-MOUNT" || got.Connections != 1 {
		t.Errorf("active mount altered: got MountPoint=%q Connections=%d", got.MountPoint, got.Connections)
	}
}

type call struct {
	method string
	args   []interface{}
}

type mockMounter struct {
	MountResponse     error
	UnmountResponse   error
	IsMountedResponse bool
	IsMountedError    error

	calls []call
}

func (m *mockMounter) Mount(source string, target string, fstype string, data string) error {
	m.calls = append(m.calls, call{"Mount", []interface{}{source, target, fstype, data}})
	return m.MountResponse
}

func (m *mockMounter) Unmount(target string) error {
	m.calls = append(m.calls, call{"Unmount", []interface{}{target}})
	return m.UnmountResponse
}

func (m *mockMounter) IsMounted(target string) (bool, error) {
	m.calls = append(m.calls, call{"IsMounted", []interface{}{target}})
	return m.IsMountedResponse, m.IsMountedError
}

func (m mockMounter) receivedCall(method string) bool {
	for _, call := range m.calls {
		if method == call.method {
			return true
		}
	}

	return false
}

func (m mockMounter) receivedCallWithArgs(method string, args ...interface{}) bool {
	search := call{method: method, args: args}
	for _, call := range m.calls {
		if reflect.DeepEqual(search, call) {
			return true
		}
	}

	return false
}

type MakeTempDirResponse struct {
	string
	error
}

type mockDirectoryMaker struct {
	MakeTempDirResponse MakeTempDirResponse
	MakeDirResponse     error
	IsDirResponse       bool

	calls []call
}

func (m *mockDirectoryMaker) IsDir(dir string) bool {
	m.calls = append(m.calls, call{"IsDir", []interface{}{dir}})
	return m.IsDirResponse
}

func (m *mockDirectoryMaker) MakeDir(dir string, mode os.FileMode) error {
	m.calls = append(m.calls, call{"MakeDir", []interface{}{dir, mode}})
	return m.MakeDirResponse
}

func (m *mockDirectoryMaker) MakeTempDir() (string, error) {
	m.calls = append(m.calls, call{"MakeTempDir", []interface{}{}})
	return m.MakeTempDirResponse.string, m.MakeTempDirResponse.error
}

func (m mockDirectoryMaker) receivedCall(method string) bool {
	for _, call := range m.calls {
		if method == call.method {
			return true
		}
	}

	return false
}

func (m mockDirectoryMaker) receivedCallWithArgs(method string, args ...interface{}) bool {
	search := call{method: method, args: args}
	for _, call := range m.calls {
		if reflect.DeepEqual(search, call) {
			return true
		}
	}

	return false
}

func genMockDb() *bolt.DB {
	db, err := bolt.Open("/tmp/docker-plugin-cephfs_test.db", 0600, &bolt.Options{Timeout: time.Second * 2})
	if err != nil {
		log.Fatalf("Error creating test database: %s", err)
	}

	if err = db.Update(func(tx *bolt.Tx) error {
		_ = tx.DeleteBucket(bucket)
		_, err := tx.CreateBucket(bucket)
		if err != nil {
			return err
		}

		return nil
	}); err != nil {
		log.Fatalf("Error setting up test database: %s", err)
	}

	return db
}

func prepareMockData(db *bolt.DB, vols []Volume) error {
	return db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		for id, v := range vols {
			d, err := serialize(v)
			if err != nil {
				return fmt.Errorf("could not serialize volume: %s", err)
			}
			err = b.Put([]byte("test."+strconv.Itoa(id+1)), d)
			if err != nil {
				return fmt.Errorf("could not insert record: %s", err)
			}
		}
		return nil
	})
}

func prepareKeyring(data string) (string, func() error) {
	f, err := ioutil.TempFile(os.TempDir(), "docker-plugin-cephfs_test.keyring")
	if err != nil {
		log.Fatalf("Could not prepare test keychain file: %s", err)
	}

	_, err = f.Write([]byte(data))
	if err != nil {
		log.Fatalf("Could not write test keychain data: %s", err)
	}

	err = f.Close()
	if err != nil {
		log.Fatalf("Could not close temporary keychain file: %s", err)
	}

	cleanup := func() error { return os.Remove(f.Name()) }
	return f.Name(), cleanup
}

func prepareTempDir() (string, func() error) {
	f, err := ioutil.TempDir(os.TempDir(), "docker-plugin-cephfs_test_mnt")
	if err != nil {
		log.Fatalf("Could not create temp dir: %s", err)
	}

	cleanup := func() error { return os.RemoveAll(f) }
	return f, cleanup
}

func must(fn func() error) {
	err := fn()

	if err == nil {
		return
	}

	panic(err)
}


type mockCephCLI struct {
	CreateSnapshotError    error
	DeleteSnapshotError    error
	CloneSnapshotError     error
	WaitCloneCompleteError error
	GetSubvolumePathResp   string
	GetSubvolumePathError  error
	DeleteSubvolumeError   error
	LastWaitTimeout        time.Duration

	calls []call
}

func (m *mockCephCLI) CreateSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName string) error {
	m.calls = append(m.calls, call{"CreateSnapshot", []interface{}{cluster, clientName, keyring, fsName, subvol, group, snapName}})
	return m.CreateSnapshotError
}

func (m *mockCephCLI) DeleteSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName string) error {
	m.calls = append(m.calls, call{"DeleteSnapshot", []interface{}{cluster, clientName, keyring, fsName, subvol, group, snapName}})
	return m.DeleteSnapshotError
}

func (m *mockCephCLI) CloneSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName, cloneName, targetGroup string) error {
	m.calls = append(m.calls, call{"CloneSnapshot", []interface{}{cluster, clientName, keyring, fsName, subvol, group, snapName, cloneName, targetGroup}})
	return m.CloneSnapshotError
}

func (m *mockCephCLI) WaitCloneComplete(cluster, clientName, keyring, fsName, cloneName, targetGroup string, timeout time.Duration) error {
	m.LastWaitTimeout = timeout
	m.calls = append(m.calls, call{"WaitCloneComplete", []interface{}{cluster, clientName, keyring, fsName, cloneName, targetGroup}})
	return m.WaitCloneCompleteError
}

func (m *mockCephCLI) GetSubvolumePath(cluster, clientName, keyring, fsName, subvol, group string) (string, error) {
	m.calls = append(m.calls, call{"GetSubvolumePath", []interface{}{cluster, clientName, keyring, fsName, subvol, group}})
	return m.GetSubvolumePathResp, m.GetSubvolumePathError
}

func (m *mockCephCLI) DeleteSubvolume(cluster, clientName, keyring, fsName, subvol, group string) error {
	m.calls = append(m.calls, call{"DeleteSubvolume", []interface{}{cluster, clientName, keyring, fsName, subvol, group}})
	return m.DeleteSubvolumeError
}

func (m mockCephCLI) receivedCall(method string) bool {
	for _, c := range m.calls {
		if c.method == method {
			return true
		}
	}
	return false
}

func Test_parseSubvolumeFromPath(t *testing.T) {
	tests := []struct {
		path      string
		wantGroup string
		wantVol   string
	}{
		{"/volumes/mygroup/myvol/789abc", "mygroup", "myvol"},
		{"/volumes/_nogroup/myvol/789abc", "", "myvol"},
		{"/other/path", "", ""},
	}
	for _, tt := range tests {
		g, v := parseSubvolumeFromPath(tt.path)
		if g != tt.wantGroup || v != tt.wantVol {
			t.Errorf("parseSubvolumeFromPath(%q) = (%q, %q), want (%q, %q)", tt.path, g, v, tt.wantGroup, tt.wantVol)
		}
	}
}

func Test_extractMDSNamespace(t *testing.T) {
	if got := extractMDSNamespace("ro,mds_namespace=ceph_fs,noatime"); got != "ceph_fs" {
		t.Errorf("extractMDSNamespace() = %q, want ceph_fs", got)
	}
	if got := extractMDSNamespace("ro,noatime"); got != "" {
		t.Errorf("extractMDSNamespace() = %q, want empty", got)
	}
}

func TestDriver_mountVolume_snapshotModeSnap(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	ceph := mockCephCLI{}
	drv := Driver{
		ClusterName:        "ceph",
		SnapshotClientName: "snapmgr",
		SnapshotKeyring:    "/etc/ceph/ceph.client.snapmgr.keyring",
		MountPath:          plugin.DefaultDockerRootDirectory,
		DB:                 &bolt.DB{},
		mnt:                &mnt,
		dir:                &dir,
		ceph:               &ceph,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName:     "admin",
		ClusterName:    "ceph",
		Keyring:        keyring,
		Servers:        []string{"localhost"},
		RemotePath:     "/volumes/mygroup/myvol/uuid",
		Subfolder:      "app/data",
		SnapshotMode:   "snap",
		SnapshotRO:     true,
		CephFS:         "ceph_fs",
		SubvolumeGroup: "mygroup",
		SubvolumeName:  "myvol",
	}

	if err := drv.mountVolume(vol, "CONT12345678"); err != nil {
		t.Fatalf("mountVolume() error = %v", err)
	}

	if !ceph.receivedCall("CreateSnapshot") {
		t.Errorf("expected CreateSnapshot to be called")
	}
	if ceph.receivedCall("CloneSnapshot") {
		t.Errorf("did not expect CloneSnapshot in snap mode")
	}
	if vol.SnapshotName == "" || vol.CloneName != "" {
		t.Errorf("unexpected SnapshotName=%q CloneName=%q", vol.SnapshotName, vol.CloneName)
	}

	expectedSource := "localhost:/volumes/mygroup/myvol/uuid/.snap/" + vol.SnapshotName + "/app/data"
	if !mnt.receivedCallWithArgs("Mount", expectedSource, "/var/lib/docker-volumes/CONT12345678", "ceph", "name=admin,secret=ABC123,ro") {
		t.Errorf("Mount not called with expected args (%s)", expectedSource)
	}
}

func TestDriver_mountVolume_snapshotModeClone(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	ceph := mockCephCLI{
		GetSubvolumePathResp: "/volumes/mygroup/docker-clone-CONT12345678/clone-uuid",
	}
	drv := Driver{
		ClusterName:        "ceph",
		SnapshotClientName: "snapmgr",
		SnapshotKeyring:    "/etc/ceph/ceph.client.snapmgr.keyring",
		MountPath:          plugin.DefaultDockerRootDirectory,
		DB:                 &bolt.DB{},
		mnt:                &mnt,
		dir:                &dir,
		ceph:               &ceph,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName:     "admin",
		ClusterName:    "ceph",
		Keyring:        keyring,
		Servers:        []string{"localhost"},
		RemotePath:     "/volumes/mygroup/myvol/uuid",
		SnapshotMode:   "clone",
		SnapshotRO:     true,
		CephFS:         "ceph_fs",
		SubvolumeGroup: "mygroup",
		SubvolumeName:  "myvol",
	}

	if err := drv.mountVolume(vol, "CONT12345678"); err != nil {
		t.Fatalf("mountVolume() error = %v", err)
	}

	for _, method := range []string{"CreateSnapshot", "CloneSnapshot", "WaitCloneComplete", "GetSubvolumePath"} {
		if !ceph.receivedCall(method) {
			t.Errorf("expected %s to be called", method)
		}
	}
	if vol.SnapshotName == "" || vol.CloneName == "" {
		t.Errorf("expected SnapshotName and CloneName to be populated")
	}

	if !mnt.receivedCallWithArgs("Mount", "localhost:/volumes/mygroup/docker-clone-CONT12345678/clone-uuid", "/var/lib/docker-volumes/CONT12345678", "ceph", "name=admin,secret=ABC123,ro") {
		t.Errorf("Mount not called with expected clone path and ro option")
	}
}

func TestDriver_mountVolume_snapshotModeClone_rollbackOnFailure(t *testing.T) {
	mnt := mockMounter{MountResponse: errors.New("mount failed")}
	dir := mockDirectoryMaker{}
	ceph := mockCephCLI{
		GetSubvolumePathResp: "/volumes/mygroup/clone-1/uuid",
	}
	drv := Driver{
		ClusterName: "ceph",
		MountPath:   plugin.DefaultDockerRootDirectory,
		DB:          &bolt.DB{},
		mnt:         &mnt,
		dir:         &dir,
		ceph:        &ceph,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName:     "admin",
		ClusterName:    "ceph",
		Keyring:        keyring,
		Servers:        []string{"localhost"},
		RemotePath:     "/volumes/mygroup/myvol/uuid",
		SnapshotMode:   "clone",
		SnapshotRO:     false,
		CephFS:         "ceph_fs",
		SubvolumeGroup: "mygroup",
		SubvolumeName:  "myvol",
	}

	if err := drv.mountVolume(vol, "CONT12345678"); err == nil {
		t.Fatalf("expected error on mount failure")
	}

	if !ceph.receivedCall("DeleteSubvolume") || !ceph.receivedCall("DeleteSnapshot") {
		t.Errorf("expected DeleteSubvolume and DeleteSnapshot rollback on mount failure")
	}
}

func TestDriver_unmountVolume_snapshotAndCloneCleanup(t *testing.T) {
	mnt := mockMounter{IsMountedResponse: true}
	dir := mockDirectoryMaker{}
	ceph := mockCephCLI{}
	drv := Driver{
		DB:   &bolt.DB{},
		mnt:  &mnt,
		dir:  &dir,
		ceph: &ceph,
	}

	vol := &Volume{
		Connections:    1,
		MountPoint:     "/mnt/test",
		ClusterName:    "ceph",
		CephFS:         "ceph_fs",
		SubvolumeGroup: "mygroup",
		SubvolumeName:  "myvol",
		SnapshotName:   "docker-snap-1",
		CloneName:      "docker-clone-1",
	}

	if err := drv.unmountVolume(vol); err != nil {
		t.Fatalf("unmountVolume() error = %v", err)
	}

	if !mnt.receivedCallWithArgs("Unmount", "/mnt/test") {
		t.Errorf("expected Unmount to be called")
	}
	if !ceph.receivedCall("DeleteSubvolume") || !ceph.receivedCall("DeleteSnapshot") {
		t.Errorf("expected DeleteSubvolume and DeleteSnapshot to be called")
	}
	if vol.SnapshotName != "" || vol.CloneName != "" || vol.MountPoint != "" || vol.Connections != 0 {
		t.Errorf("expected volume snapshot/clone/mount state to be cleared, got %+v", vol)
	}
}

func Test_parseCloneTimeout(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    time.Duration
		wantErr bool
	}{
		{"empty", "", 0, false},
		{"whitespace", "   ", 0, false},
		{"duration seconds", "90s", 90 * time.Second, false},
		{"duration minutes", "5m", 5 * time.Minute, false},
		{"integer seconds", "120", 120 * time.Second, false},
		{"zero", "0", 0, true},
		{"negative", "-10s", 0, true},
		{"invalid", "abc", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCloneTimeout(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseCloneTimeout(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("parseCloneTimeout(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestNewDriver_CloneTimeoutEnv(t *testing.T) {
	db := genMockDb()
	defer must(db.Close)
	defer os.Clearenv()

	if err := os.Setenv("CLONE_TIMEOUT", "3m"); err != nil {
		t.Fatalf("unable to set CLONE_TIMEOUT: %v", err)
	}
	got := NewDriver(db)
	if got.CloneTimeout != 3*time.Minute {
		t.Errorf("NewDriver().CloneTimeout = %v, want %v", got.CloneTimeout, 3*time.Minute)
	}

	if err := os.Setenv("CLONE_TIMEOUT", "invalid"); err != nil {
		t.Fatalf("unable to set CLONE_TIMEOUT: %v", err)
	}
	gotFallback := NewDriver(db)
	if gotFallback.CloneTimeout != defaultCloneTimeout {
		t.Errorf("NewDriver().CloneTimeout fallback = %v, want %v", gotFallback.CloneTimeout, defaultCloneTimeout)
	}
}

func TestDriver_mountVolume_snapshotModeClone_customTimeout(t *testing.T) {
	mnt := mockMounter{}
	dir := mockDirectoryMaker{}
	ceph := mockCephCLI{
		GetSubvolumePathResp: "/volumes/mygroup/docker-clone-CONT12345678/clone-uuid",
	}
	drv := Driver{
		ClusterName:  "ceph",
		CloneTimeout: 2 * time.Minute,
		MountPath:    plugin.DefaultDockerRootDirectory,
		DB:           &bolt.DB{},
		mnt:          &mnt,
		dir:          &dir,
		ceph:         &ceph,
	}

	keyring, cleanup := prepareKeyring("[client.admin]\nkey = ABC123")
	defer must(cleanup)

	vol := &Volume{
		ClientName:     "admin",
		ClusterName:    "ceph",
		Keyring:        keyring,
		Servers:        []string{"localhost"},
		RemotePath:     "/volumes/mygroup/myvol/uuid",
		SnapshotMode:   "clone",
		SnapshotRO:     true,
		CephFS:         "ceph_fs",
		SubvolumeGroup: "mygroup",
		SubvolumeName:  "myvol",
		CloneTimeout:   5 * time.Minute,
	}

	if err := drv.mountVolume(vol, "CONT12345678"); err != nil {
		t.Fatalf("mountVolume() error = %v", err)
	}
	if ceph.LastWaitTimeout != 5*time.Minute {
		t.Errorf("WaitCloneComplete timeout = %v, want %v", ceph.LastWaitTimeout, 5*time.Minute)
	}
}
