# LightStar

[![Build Status](https://travis-ci.org/danieldin95/lightstar.svg?branch=master)](https://travis-ci.org/danieldin95/lightstar)
[![Go Report Card](https://goreportcard.com/badge/github.com/danieldin95/lightstar)](https://goreportcard.com/report/danieldin95/lightstar)
[![GPL 3.0 License](https://img.shields.io/badge/License-GPL%203.0-blue.svg)](LICENSE)

This software makes it easier for you to control virtual compute, network and storage resource.

![login](misc/images/login.png "Login LightStars")
![newvm](misc/images/newvm.png "Create a Virtual Machine")
![listvms](misc/images/listvms.png "List Virtual Machines")
![showvm](misc/images/showvm.png "Show Virtual Machine")

## Command line client

`startctl` talks to a running instance the same way the web UI does.

```bash
make startctl
startctl version                     # server version, user, hypervisor
startctl hyper                       # cpu and memory of the host
startctl guest list
startctl guest create vm-01 --cpu 2 --mem 2048 --disk 10 --start
startctl guest show vm-01
startctl guest stop vm-01
startctl guest remove vm-01 --force
startctl datastore list
startctl datastore create datastore@05
startctl network create vlan-100 --mode nat --address 10.10.0.1
```

`startctl --help` lists guest devices and snapshots, network and storage
operations, console and XML exports, and history. Use `--host <name>` for a
configured zone and `--verify` to validate the TLS certificate. For API
responses, `--json` preserves the original JSON. Volume downloads and viewer
configuration go to stdout and can be redirected to a file.

For loopback URLs, `startctl` reads the selected user's password from
`$LIGHTSTAR_CONF/auth.json` when that directory is set. Otherwise it looks in
`/etc/lightstar/auth.json` and then `/opt/lightstar/conf/auth.json`. The
default user is `admin`. Use `--auth-file` or `LIGHTSTAR_AUTH_FILE` to select
a file explicitly. `--password` and `LIGHTSTAR_PASSWORD` take precedence.
Remote URLs require an explicit password or auth file.

Run `make test-e2e` against a running test server to exercise the CLI and verify
state changes. See [the scenario guide](tests/README.md) for setup and coverage.

## Ubuntu Server

## Check Intel VT-x or AMD-V

    lscpu | egrep '(vmx|svm)'

## Disable SELinux firstly

    cat > /etc/sysconfig/selinux <<EOF
    SELINUX=disabled
    SELINUXTYPE=targeted
    EOF
    
    reboot

## Install from binary package

    curl -L -o /tmp/lightstar.bin \
      https://github.com/danieldin95/lightstars/releases/download/v0.9.4/lightstar-debian-0.9.4.bin
    chmod +x /tmp/lightstar.bin
    /tmp/lightstar.bin

## Enable and Start service

    systemctl enable --now libvirtd
    systemctl enable --now lightstar

## Upload a Linux ISO file

    cd /lightstar/datastore/01
    wget http://mirrors.aliyun.com/centos/7.7.1908/isos/x86_64/CentOS-7-x86_64-Minimal-1908.iso

## Open WebUI in browser

    https://your-machine-address:10010

## Get Username and Password

    cat /etc/lightstar.auth
