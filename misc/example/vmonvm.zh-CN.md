[English](vmonvm.md) | [简体中文](vmonvm.zh-CN.md)

# 虚拟机嵌套虚拟机

## 在宿主机上启用嵌套虚拟化

    cat /sys/module/kvm_amd/parameters/nested

    cat  > /etc/modprobe.d/kvm.conf <<EOF
    # Intel
    options kvm_intel nested=1
    #
    # AMD
    options kvm_amd nested=1

    EOF

    modprobe -r kvm_intel
    modprobe -a kvm_intel

    ##
    cat /sys/module/kvm_intel/parameters/nested


## 在客户机上配置 host-mode

    virt edit xxx

    <cpu mode="host-passthrough" check="full"/>
