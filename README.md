# Docker Volume Plugin for CephFS
Brindster was inspired by other similar plugins, and built a docker volume plugin that didn't require
the secrets to be passed to the driver, but instead one that could read from keyring
files instead.

Forked from [Brindster/docker-plugin-cephfs](https://github.com/Brindster/docker-plugin-cephfs){:target=_blank}/[hub.docker.com](https://hub.docker.com/r/brindster/docker-plugin-cephfs){:target=_blank} specifically to address better security of cephfs clients by removing the need to provide a cephfs client at minimum read access to / of the cephfs filesystem. Now available as [Github source](https://github.com/dwarfsoft-com/docker-plugin-cephfs){:target=_blank}/[Docker Hub Plugin](https://hub.docker.com/r/dwarfsoft/docker-plugin-cephfs){:target=_blank}/[GHCR.io Plugin](https://ghcr.io/dwarfsoft-com/docker-plugin-cephfs){:target=_blank}

## Requirements
Since this plugin reads from your keyring files, it requires the folder `/etc/ceph` to
exist and be readable by the docker user. Keyring files should be stored in this folder
in order to be discoverable by the plugin.

Keyring files are expected to follow the naming pattern `ceph.client.admin.keyring` by 
default where `ceph` is the name of the cluster and `admin` is the name of the client.

## Ceph client creation
To create a client on your ceph cluster, you can run a command similar to the following:
```shell script
ceph auth get-or-create client.dockeruser mon 'allow r' osd 'allow rw' mds 'allow' \
> /etc/ceph/ceph.client.dockeruser.keyring
```
Then, copy over this keyring file to your docker hosts.

### FORK UPDATE - What's different in dwarfsoft/docker-plugin-cephfs
Preferably for security the better method is to first create volumes/subvolumes and then 
get-or-create the client to provide the path to that path using 
`ceph fs subvolumegroup create <ceph_fs_name> <subvolume_group_name>` followed by 
`ceph fs subvolume create <ceph_fs_name> <volume_name> --group_name <subvolume_group_name>`, 
and then extracting the full path to that location through 
`ceph fs subvolume getpath <ceph_fs_name> <volume_name> <subvolume_group_name>`.

```shell script
ceph fs subvolumegroup create ceph_fs mygroup
ceph fs subvolume create ceph_fs myvolume --group_name mygroup
# Get the path to the volume:
volume_dir=$(ceph fs subvolume getpath ceph_fs myvolume mygroup)
```

To now provide the authorization first by running 
`ceph auth get-or-create <client_name>` (here I specify key-type to avoid warnings about 
unsecure aes keytypes), then follow that up with 
`ceph fs authorize <ceph_fs_name> <client_name> <volume_dir> rw`:

```shell script
# Provide access for auth client to the location on the mds:
ceph auth get-or-create myclient --key-type=aes256k 
ceph fs authorize ceph_fs myclient $volume_dir rw 
```

### Why? Justifications
I have been using this in docker swarm for almost a year, across hundreds of volume paths and at least 50 cephfs clients. 
I noticed if I happened to create a volume with the wrong client for the path I required that it still had read access.
Brindster built the plugin on the assumption that the / access would be rw and the plugin could then force create
a path if it did not yet exist. My workflow had the volumes and subvolume groups pre-created, so I capped my access to 
include `"/ r "` in the `ceph auth get-or-create` line. This has always felt incorrect from a filesystem access form.
As an Infrastructure Engineer and managing many different filesystems over my career I operate from the least-privileged 
position where at all possible. First principles required me to remove the / access for every client to leave my cluster
protected from myself.

## Installation
### Installing from Docker Hub
```shell script
docker plugin install --alias cephfs dwarfsoft/docker-plugin-cephfs \
CLUSTER_NAME=ceph \
CLIENT_NAME=admin \
SERVERS=ceph1,ceph2,ceph3
```

### Installing from GHCR.io
```shell script
docker plugin install --alias cephfs ghcr.io/dwarfsoft-com/docker-plugin-cephfs \
CLUSTER_NAME=ceph \
CLIENT_NAME=admin \
SERVERS=ceph1,ceph2,ceph3
```
### Common Installation Settings
There are three settings that can be modified on the plugin during installation. These
settings act as default values, all of them are overridable when creating volumes.
* *CLUSTER_NAME* is the default name of the cluster. Defaults to _ceph_.
* *CLIENT_NAME* is the default name of the client. Defaults to _admin_.
* *SERVERS* is a comma-delimited list of ceph monitors to connect to. Defaults to _localhost_.

Also, debug mode can be enabled on the plugin to output verbose logs during plugin operation.
Debug mode is enabled using the `DEBUG_MODE=1` value.

## Usage
Create a volume directly from the command line:
```shell script
docker volume create --driver cephfs test
docker run -it --rm -v test:/data busybox sh
```

Alternatively, use from a docker-compose file:
```yaml
version: '3'

services:
  app:
    image: nginx
    volumes:
      - test:/data

volumes:
    test:
        driver: cephfs
```

## Driver options
The following options are available:
* *client_name*:  The client name to connect using. Defaults to the value set on the plugin.
* *cluster_name*: The cluster name to connect to. Defaults to the value set on the plugin.
* *keyring*:      The path to the keyring file. Defaults to '/etc/ceph/%cluster_name%.client.%client_name%.keyring'.
* *mount_opts*:   Comma separated list of additional mount options
* *remote_path*:  The path on the remote server to mount to. Defaults to the volume name. 
* *servers*:      Comma separated list of servers to connect to. Defaults to the value set on the plugin.
* *create_mount*: Boolean value (true/false: defaults to false if not provided) to return operation to Brindsters default mount steps. If true, read access to / is required for the supplied client.

```yaml
version: '3'

services:
  app:
    image: nginx
    volumes:
      - test:/data

volumes:
    test:
        driver: cephfs
        driver_opts:
            client_name: dockeruser
            keyring: /etc/ceph/dockeruser.keyring
            mount_opts: mds_namespace=ceph_fs
            remote_path: /volumes/mygroup/myvolume/789abc39-a84e-91ce-1234-321fa7a12345
            servers: 192.168.1.10,ceph-mon.internal.example.com:16789
            create_mount: true
```
