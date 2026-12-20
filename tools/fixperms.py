"""Fix a .fpk built on Windows: owner root, cmd/* and bin/* 0755, directories 0755, other files 0644.
Strips CRLF from cmd/* scripts. Also rewrites the nested app.tgz. Usage: python fixperms.py app.fpk"""
import io, sys, tarfile

def fix(ti):
    ti.uid = ti.gid = 0
    ti.uname = ti.gname = "root"
    exe = ti.name.startswith(("cmd/", "bin/", "./bin/")) or "/bin/" in ti.name
    ti.mode = 0o755 if ti.isdir() or exe else 0o644
    return ti

def repack(data):
    out = io.BytesIO()
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as t, \
         tarfile.open(fileobj=out, mode="w:gz", format=tarfile.GNU_FORMAT) as o:
        for m in t.getmembers():
            b = t.extractfile(m).read() if m.isfile() else None
            if m.isfile() and m.name.removeprefix("./").startswith("cmd/"):
                b = b.replace(b"\r\n", b"\n")  # CRLF breaks the scripts
                m.size = len(b)
            if m.name == "app.tgz":
                b = repack(b)
                m.size = len(b)
            o.addfile(fix(m), io.BytesIO(b) if b is not None else None)
    return out.getvalue()

path = sys.argv[1]
data = repack(open(path, "rb").read())
open(path, "wb").write(data)
