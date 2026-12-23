#!/usr/bin/env python3
"""Build a deterministic OpenWrt .ipk package using stdlib tarfile."""

import argparse
import io
import os
import tarfile
import time


def add_bytes(tf: tarfile.TarFile, arcname: str, data: bytes, mode: int, mtime: int) -> None:
    ti = tarfile.TarInfo(name=arcname)
    ti.size = len(data)
    ti.mode = mode
    ti.uid = 0
    ti.gid = 0
    ti.uname = "root"
    ti.gname = "root"
    ti.mtime = mtime
    tf.addfile(ti, io.BytesIO(data))


def add_file(tf: tarfile.TarFile, arcname: str, src: str, mode: int, mtime: int) -> None:
    with open(src, "rb") as f:
        add_bytes(tf, arcname, f.read(), mode, mtime)


def make_targz(items, mtime: int) -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz", format=tarfile.USTAR_FORMAT) as tf:
        for arcname, payload, mode, is_path in items:
            if is_path:
                add_file(tf, arcname, payload, mode, mtime)
            else:
                add_bytes(tf, arcname, payload, mode, mtime)
    return buf.getvalue()


def main() -> None:
    parser = argparse.ArgumentParser(description="Build OpenWrt .ipk package for msd-prewarm")
    parser.add_argument("--version", required=True, help="Package version (e.g. 0.1.0)")
    parser.add_argument("--arch", required=True, help="OpenWrt architecture (e.g. x86_64, aarch64_generic)")
    parser.add_argument("--binary", required=True, help="Path to compiled msd-prewarm binary")
    parser.add_argument("--out", required=True, help="Output .ipk path")
    args = parser.parse_args()

    root = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
    mtime = int(time.time())

    data_entries = [
        ("./usr/bin/msd-prewarm", args.binary, 0o755, True),
        ("./etc/config/msd_prewarm", os.path.join(root, "openwrt/msd_prewarm.config"), 0o644, True),
        ("./etc/init.d/msd_prewarm", os.path.join(root, "openwrt/msd_prewarm.init"), 0o755, True),
        ("./usr/share/luci/menu.d/luci-app-msd_prewarm.json", os.path.join(root, "luci/usr/share/luci/menu.d/luci-app-msd_prewarm.json"), 0o644, True),
        ("./usr/share/rpcd/acl.d/luci-app-msd_prewarm.json", os.path.join(root, "luci/usr/share/rpcd/acl.d/luci-app-msd_prewarm.json"), 0o644, True),
        ("./www/luci-static/resources/view/msd_prewarm.js", os.path.join(root, "luci/www/luci-static/resources/view/msd_prewarm.js"), 0o644, True),
    ]

    installed_size = sum(os.path.getsize(src) for _, src, _, _ in data_entries)
    data_targz = make_targz(data_entries, mtime)

    control_text = (
        f"Package: msd-prewarm\n"
        f"Version: {args.version}-1\n"
        f"Depends: libc\n"
        f"Section: net\n"
        f"Architecture: {args.arch}\n"
        f"Installed-Size: {installed_size}\n"
        f"Maintainer: Sowevo <i@sowevo.com>\n"
        f"Source: https://github.com/Sowevo/msd-prewarm\n"
        f"Description: OpenWrt msd_lite sidecar pre-warmer with LuCI UI for faster IPTV channel switching\n"
    ).encode("utf-8")

    conffiles_text = b"/etc/config/msd_prewarm\n"

    postinst_text = (
        "#!/bin/sh\n"
        "[ -n \"${IPKG_INSTROOT}\" ] && exit 0\n"
        "rm -rf /tmp/luci-indexcache /tmp/luci-modulecache\n"
        "/etc/init.d/rpcd restart >/dev/null 2>&1 || true\n"
        "/etc/init.d/msd_prewarm enable >/dev/null 2>&1 || true\n"
        "/etc/init.d/msd_prewarm restart >/dev/null 2>&1 || true\n"
        "exit 0\n"
    ).encode("utf-8")

    prerm_text = (
        "#!/bin/sh\n"
        "[ -n \"${IPKG_INSTROOT}\" ] && exit 0\n"
        "/etc/init.d/msd_prewarm stop >/dev/null 2>&1 || true\n"
        "/etc/init.d/msd_prewarm disable >/dev/null 2>&1 || true\n"
        "exit 0\n"
    ).encode("utf-8")

    control_targz = make_targz(
        [
            ("./control", control_text, 0o644, False),
            ("./conffiles", conffiles_text, 0o644, False),
            ("./postinst", postinst_text, 0o755, False),
            ("./prerm", prerm_text, 0o755, False),
        ],
        mtime,
    )

    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    with tarfile.open(args.out, mode="w:gz", format=tarfile.USTAR_FORMAT) as outer:
        add_bytes(outer, "./debian-binary", b"2.0\n", 0o644, mtime)
        add_bytes(outer, "./control.tar.gz", control_targz, 0o644, mtime)
        add_bytes(outer, "./data.tar.gz", data_targz, 0o644, mtime)

    print(f"Built {args.out} ({os.path.getsize(args.out)} bytes)")


if __name__ == "__main__":
    main()
