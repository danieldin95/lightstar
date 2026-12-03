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

`lightstarctl` talks to a running instance the same way the web UI does.

```bash
make lightstarctl
export LIGHTSTAR_URL=https://127.0.0.1:10010 LIGHTSTAR_PASSWORD=secret

lightstarctl version                     # server version, user, hypervisor
lightstarctl hyper                       # cpu and memory of the host
lightstarctl guest list
lightstarctl guest create vm-01 --cpu 2 --mem 2048 --disk 10 --start
lightstarctl guest show vm-01
lightstarctl guest stop vm-01
lightstarctl guest remove vm-01 --force
lightstarctl datastore list
lightstarctl datastore create datastore@05
lightstarctl network create vlan-100 --mode nat --address 10.10.0.1
```

`--json` prints the raw API answer, `--password` (or `LIGHTSTAR_PASSWORD`) is
required, `--verify` turns TLS verification on. `lightstarctl --help` lists all
commands.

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
