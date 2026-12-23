package android_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Radon10043/kia/pkg/cli"
	"github.com/Radon10043/kia/pkg/os/android"
	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/Radon10043/kia/pkg/repro"
	"github.com/Radon10043/kia/pkg/workspace"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

func setupFakeWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ws, "Makefile"), []byte("all:\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "config", "android"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "config", "android", "android.toml"), []byte(`profile = "server"
arch = "x86_64"
lto = "none"
local = true
stamp = true
notrim = true
kasan = "generic"
kcsan = false
debug = false
defconfig_fragments = []
bazel_args = []

[artifacts]
decompress_dwarf = true
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "config", "android", "repro.cfg"), []byte(`{
  "name": "android",
  "target": "linux/amd64",
  "workdir": "__WORKDIR__",
  "syzkaller": "__SYZKALLER__"
}
`), 0o644))
	return ws
}

func writeFakeAndroidTree(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tools"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "tools", "bazel"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "common", "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "common", "Makefile"), []byte("VERSION = 6\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "common", "scripts", "decode_stacktrace.sh"), []byte("#!/bin/sh\ncat\n"), 0o755))

	dist := filepath.Join(root, "out", "server_x86_64", "dist")
	require.NoError(t, os.MkdirAll(dist, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "bzImage"), []byte("fake-bzimage"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "vmlinux"), []byte{0x7f, 'E', 'L', 'F', 0x02}, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dist, "initramfs.img"), []byte("fake-initramfs"), 0o644))
	bazelServer := filepath.Join(root, "bazel-bin", "common-modules", "virtual-device", "server_x86_64")
	require.NoError(t, os.MkdirAll(bazelServer, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bazelServer, "incrementalfs.ko"), []byte{0x7f, 'E', 'L', 'F', 0x02}, 0o644))
}

func writeFakeDebianImage(t *testing.T, ws string) (string, string) {
	t.Helper()
	imgDir := filepath.Join(ws, ".workdir", "image", "debian", "trixie")
	require.NoError(t, os.MkdirAll(imgDir, 0o755))
	img := filepath.Join(imgDir, "trixie.img")
	key := filepath.Join(imgDir, "trixie.id_rsa")
	require.NoError(t, os.WriteFile(img, make([]byte, 4096), 0o644))
	require.NoError(t, os.WriteFile(key, []byte("fake-key"), 0o600))
	return img, key
}

func writeFakeSyzDir(t *testing.T, dir string, withAndroidTarget bool) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte("all:\n"), 0o644))
	targetOS := "linux"
	if withAndroidTarget {
		targetOS = "android"
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "sys", "android"), 0o755))
	}
	targetDir := filepath.Join(dir, "bin", targetOS+"_amd64")
	require.NoError(t, os.MkdirAll(targetDir, 0o755))
	for _, p := range []string{
		filepath.Join(dir, "bin", "syz-symbolize"),
		filepath.Join(dir, "bin", "syz-prog2c"),
		filepath.Join(dir, "bin", "syz-crush"),
		filepath.Join(targetDir, "syz-execprog"),
		filepath.Join(targetDir, "syz-executor"),
	} {
		require.NoError(t, os.WriteFile(p, []byte{0x7f, 'E', 'L', 'F', 0x02}, 0o755))
	}
}

func TestRegisteredActionsAndZeroShorthands(t *testing.T) {
	root := cli.NewRootCommand(&platform.Runtime{})

	topGot := map[string]*cobra.Command{}
	for _, c := range root.Commands() {
		topGot[c.Name()] = c
	}
	require.Contains(t, topGot, "android")
	require.Contains(t, topGot["android"].Short, "Android")

	subs := map[string]bool{}
	for _, sub := range topGot["android"].Commands() {
		subs[sub.Name()] = true
	}
	for _, act := range []string{"build", "create-image", "qemu", "exec", "symbolize", "prog2c", "extract", "crush", "doctor"} {
		require.True(t, subs[act], "missing expected subcommand %q under android", act)
	}

	cli.VisitAllFlags(root, func(c *cobra.Command, f *pflag.Flag) {
		require.Empty(t, f.Shorthand, "command %q flag -%s must not have a shorthand", c.CommandPath(), f.Name)
	})
}

func TestAndroidLegacyOrderHintAndDoctor(t *testing.T) {
	ws := setupFakeWorkspace(t)
	var out, errOut bytes.Buffer

	err := cli.Execute(context.Background(), []string{"-workspace", ws, "-dry-run", "build", "android"}, &out, &errOut)
	require.Error(t, err)
	require.Equal(t, proc.ExitUsage, proc.ExitCode(err))
	require.Contains(t, err.Error(), `did you mean "kia android build"?`)

	out.Reset()
	err = cli.Execute(context.Background(), []string{"-workspace", ws, "android", "doctor", "-json"}, &out, &errOut)
	require.NoError(t, err)
	var checks []platform.DoctorCheck
	require.NoError(t, json.Unmarshal(out.Bytes(), &checks))
	require.NotEmpty(t, checks)
}

func TestDefaultPortsPathsAndTargets(t *testing.T) {
	p := &android.Platform{}
	require.Equal(t, platform.Ports{SSH: 28241, QMP: 28242, Monitor: 28243}, p.DefaultPorts())

	wsRoot := setupFakeWorkspace(t)
	paths := p.DefaultPaths(workspace.Workspace{Root: wsRoot})
	require.Equal(t, filepath.Join(wsRoot, ".workdir", "kernel", "android"), paths.KernelDir)
	require.Equal(t, filepath.Join(wsRoot, "config", "android", "android.toml"), paths.ConfigFile)
	require.Equal(t, filepath.Join(wsRoot, ".workdir", "image", "debian", "trixie", "trixie.img"), paths.ImagePath)

	x86, err := android.NormalizeArch("amd64")
	require.NoError(t, err)
	require.Equal(t, "x86_64", x86.KleafArch)
	require.Equal(t, "bzImage", x86.KernelName)

	arm64, err := android.NormalizeArch("arm64")
	require.NoError(t, err)
	require.Equal(t, "aarch64", arm64.KleafArch)
	require.Equal(t, "Image", arm64.KernelName)

	target, relDist, err := android.ResolveKleafTarget("server", x86)
	require.NoError(t, err)
	require.Equal(t, "//common-modules/virtual-device:server_x86_64_dist", target)
	require.Equal(t, filepath.Join("out", "server_x86_64", "dist"), relDist)

	target, relDist, err = android.ResolveKleafTarget("gki", arm64)
	require.NoError(t, err)
	require.Equal(t, "//common-modules/virtual-device:virtual_device_aarch64_dist", target)
	require.Equal(t, filepath.Join("out", "virtual_device_aarch64", "dist"), relDist)

	target, relDist, err = android.ResolveKleafTarget("kernel", x86)
	require.NoError(t, err)
	require.Equal(t, "//common:kernel_x86_64_dist", target)
	require.Equal(t, filepath.Join("out", "kernel_x86_64", "dist"), relDist)
}

func TestParseBuildConfigValidation(t *testing.T) {
	ws := setupFakeWorkspace(t)
	cfg, err := android.ParseBuildConfig(filepath.Join(ws, "config", "android", "android.toml"))
	require.NoError(t, err)
	require.Equal(t, "server", cfg.Profile)
	require.Equal(t, "x86_64", cfg.Arch)
	require.Equal(t, "none", cfg.LTO)
	require.True(t, cfg.Local)
	require.True(t, cfg.NoTrim)
	require.True(t, cfg.DecompressDWARF)

	badPath := filepath.Join(ws, "bad.toml")
	require.NoError(t, os.WriteFile(badPath, []byte("unknown_field = 123\n"), 0o644))
	_, err = android.ParseBuildConfig(badPath)
	require.Error(t, err)
}

func TestAndroidBuildDryRun(t *testing.T) {
	ws := setupFakeWorkspace(t)
	androidRoot := filepath.Join(ws, ".workdir", "kernel", "android")
	writeFakeAndroidTree(t, androidRoot)
	bazelCache := filepath.Join(androidRoot, ".bazel_cache")
	require.NoError(t, os.MkdirAll(bazelCache, 0o755))

	var out, errOut bytes.Buffer
	err := cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "build",
		"-stamp",
		"-kasan", "generic",
		"-defconfig-fragment", "//local:checkers",
		"-jobs", "12",
		"-no-decompress-dwarf",
	}, &out, &errOut)
	require.NoError(t, err)
	got := out.String()
	require.Contains(t, got, filepath.Join(androidRoot, "tools", "bazel"))
	require.Contains(t, got, "--output_user_root="+bazelCache+" run")
	require.Contains(t, got, "--config=local")
	require.Contains(t, got, "--config=stamp")
	require.Contains(t, got, "--lto=none")
	require.Contains(t, got, "--notrim")
	require.Contains(t, got, "--kasan_generic")
	require.Contains(t, got, "--defconfig_fragment=//local:checkers")
	require.Contains(t, got, "--jobs=12 --make_jobs=12")
	require.Contains(t, got, "//common-modules/virtual-device:server_x86_64_dist")
	require.Contains(t, got, "--destdir="+filepath.Join(androidRoot, "out", "server_x86_64", "dist"))

	// Default build inherits stamp = true and kasan = "generic";
	// -no-stamp and -kasan none disable them cleanly.
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "build",
	}, &out, &errOut)
	require.NoError(t, err)
	require.Contains(t, out.String(), "--config=stamp")
	require.Contains(t, out.String(), "--kasan_generic")

	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "build", "-no-stamp", "-kasan", "none",
	}, &out, &errOut)
	require.NoError(t, err)
	require.NotContains(t, out.String(), "--config=stamp")
	require.NotContains(t, out.String(), "--kasan_generic")

	// Live build archives unstripped bazel-bin .ko modules into <dist>/modules/
	// and cleans stale .ko entries from prior builds.
	staleModDir := filepath.Join(androidRoot, "out", "server_x86_64", "dist", "modules")
	require.NoError(t, os.MkdirAll(staleModDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(staleModDir, "stale.ko"), []byte("old"), 0o644))
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws,
		"android", "build", "-no-decompress-dwarf",
	}, &out, &errOut)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(staleModDir, "incrementalfs.ko"))
	require.NoFileExists(t, filepath.Join(staleModDir, "stale.ko"))
	require.Contains(t, out.String(), "[build] modules:")
}

func TestAndroidQEMUDryRunVirtioUSBAndCuttlefish(t *testing.T) {
	ws := setupFakeWorkspace(t)
	androidRoot := filepath.Join(ws, ".workdir", "kernel", "android")
	writeFakeAndroidTree(t, androidRoot)
	writeFakeDebianImage(t, ws)

	// Default Tier-1 server profile: virtio-blk-pci + virtio-net-pci + 8250.nr_uarts=4.
	var out, errOut bytes.Buffer
	err := cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "qemu", "-gdb",
	}, &out, &errOut)
	require.NoError(t, err)
	got := out.String()
	require.Contains(t, got, "qemu-system-x86_64")
	require.Contains(t, got, "virtio-blk-pci,drive=hd0")
	require.Contains(t, got, "virtio-net-pci,netdev=net0")
	require.Contains(t, got, "hostfwd=tcp:127.0.0.1:28241-:22")
	require.Contains(t, got, "root=/dev/vda net.ifnames=0 8250.nr_uarts=4 console=ttyS0 ftrace_dump_on_oops nokaslr")
	require.Contains(t, got, "-snapshot")

	// Pure GKI USB xHCI storage fallback.
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "qemu", "-storage", "usb", "-nic", "e1000",
	}, &out, &errOut)
	require.NoError(t, err)
	got = out.String()
	require.Contains(t, got, "qemu-xhci,id=xhci")
	require.Contains(t, got, "usb-storage,bus=xhci.0,drive=rootdisk")
	require.Contains(t, got, "e1000,netdev=net0")
	require.Contains(t, got, "root=/dev/sda net.ifnames=0 8250.nr_uarts=4 console=ttyS0 ftrace_dump_on_oops")

	// Cuttlefish backend dry-run.
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "qemu", "-backend", "cuttlefish", "-instance", "2",
	}, &out, &errOut)
	require.NoError(t, err)
	got = out.String()
	require.Contains(t, got, "launch_cvd")
	require.Contains(t, got, "-kernel_path="+filepath.Join(androidRoot, "out", "server_x86_64", "dist", "bzImage"))
	require.Contains(t, got, "-initramfs_path="+filepath.Join(androidRoot, "out", "server_x86_64", "dist", "initramfs.img"))
	require.Contains(t, got, "--base_instance_num=2")
}

func TestAndroidExecDryRunSSHModulesAndADB(t *testing.T) {
	ws := setupFakeWorkspace(t)
	androidRoot := filepath.Join(ws, ".workdir", "kernel", "android")
	writeFakeAndroidTree(t, androidRoot)
	writeFakeDebianImage(t, ws)
	syzDir := filepath.Join(ws, ".workdir", "syzkaller")
	writeFakeSyzDir(t, syzDir, false)

	reproC := filepath.Join(ws, ".workdir", "repro", "repro.c")
	require.NoError(t, os.MkdirAll(filepath.Dir(reproC), 0o755))
	require.NoError(t, os.WriteFile(reproC, []byte("int main(void) { return 0; }\n"), 0o644))

	// SSH C execution with GKI .ko module auto-insmod.
	var out, errOut bytes.Buffer
	err := cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "exec", "-module", "incrementalfs.ko", reproC,
	}, &out, &errOut)
	require.NoError(t, err)
	got := out.String()
	require.Contains(t, got, "ssh -i "+filepath.Join(ws, ".workdir", "image", "debian", "trixie", "trixie.id_rsa")+" -p 28241 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null root@127.0.0.1 'cat > /tmp/incrementalfs.ko && chmod 0644 /tmp/incrementalfs.ko' < ")
	require.Contains(t, got, "incrementalfs.ko")
	require.Contains(t, got, "insmod /tmp/incrementalfs.ko")
	require.Contains(t, got, "gcc repro.c -O2 -pthread -static -o repro.out")
	require.NotContains(t, got, "ssh upload ")

	// Archived <dist>/modules/incrementalfs.ko takes precedence over shared bazel-bin.
	distMod := filepath.Join(androidRoot, "out", "server_x86_64", "dist", "modules", "incrementalfs.ko")
	require.NoError(t, os.MkdirAll(filepath.Dir(distMod), 0o755))
	require.NoError(t, os.WriteFile(distMod, []byte("dist-ko"), 0o644))
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "exec", "-module", "incrementalfs.ko", reproC,
	}, &out, &errOut)
	require.NoError(t, err)
	require.Contains(t, out.String(), filepath.Join("out", "server_x86_64", "dist", "modules", "incrementalfs.ko"))
	require.NotContains(t, out.String(), "bazel-bin")

	// SSH syz execution (upstream syzkaller resolves targetOS=linux).
	reproSyz := filepath.Join(ws, ".workdir", "repro", "repro.syz")
	require.NoError(t, os.WriteFile(reproSyz, []byte("# {\"procs\":4,\"sandbox\":\"android\"}\ngetpid()\n"), 0o644))
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "exec", reproSyz,
	}, &out, &errOut)
	require.NoError(t, err)
	got = out.String()
	require.Contains(t, got, "-os=linux")
	require.Contains(t, got, "-procs=4")
	require.Contains(t, got, "-sandbox=android")

	// ADB execution with NDK clang cross-compile.
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "exec",
		"-adb", "127.0.0.1:6520",
		"-adb-root", "-permissive",
		"-arch", "arm64", "-api-level", "34",
		reproC,
	}, &out, &errOut)
	require.NoError(t, err)
	got = out.String()
	require.Contains(t, got, "adb -s 127.0.0.1:6520 root")
	require.Contains(t, got, "setenforce 0")
	require.Contains(t, got, "aarch64-linux-android34-clang")
	require.Contains(t, got, "/data/local/tmp/repro.out")
}

func TestNormalizeKleafPathsAndSymbolizeDryRun(t *testing.T) {
	in := []byte("WARNING: fs/inode.c:408 at drop_nlink+0x98/0xa0 proc/self/cwd/common/fs/inode.c:408\n" +
		" f2fs_rename2+0x1971/0x1ea0 /proc/self/cwd/common/fs/f2fs/namei.c:1370\n")
	norm := string(android.NormalizeKleafPaths(in))
	require.NotContains(t, norm, "proc/self/cwd")
	require.Contains(t, norm, "drop_nlink+0x98/0xa0 fs/inode.c:408")
	require.Contains(t, norm, "f2fs_rename2+0x1971/0x1ea0 fs/f2fs/namei.c:1370")

	ws := setupFakeWorkspace(t)
	androidRoot := filepath.Join(ws, ".workdir", "kernel", "android")
	writeFakeAndroidTree(t, androidRoot)
	syzDir := filepath.Join(ws, ".workdir", "syzkaller")
	writeFakeSyzDir(t, syzDir, false)

	logPath := filepath.Join(ws, ".workdir", "repro", "kernel.log")
	require.NoError(t, os.MkdirAll(filepath.Dir(logPath), 0o755))
	require.NoError(t, os.WriteFile(logPath, in, 0o644))

	var out, errOut bytes.Buffer
	err := cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "symbolize", "-log", logPath, "-output", "-",
	}, &out, &errOut)
	require.NoError(t, err)
	got := out.String()
	require.Contains(t, got, "syz-symbolize")
	require.Contains(t, got, "-os=linux")
	require.Contains(t, got, "-arch=amd64")
	require.Contains(t, got, "-kernel_src="+filepath.Join(androidRoot, "common"))
	require.Contains(t, got, "-kernel_obj="+filepath.Join(androidRoot, "out", "server_x86_64", "dist"))

	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "symbolize", "-decode-stacktrace", "-log", logPath, "-output", "-",
	}, &out, &errOut)
	require.NoError(t, err)
	require.Contains(t, out.String(), "decode_stacktrace.sh")

	// Live symbolize stages vmlinux.uncompressed and bazel-bin .ko modules
	// into the temporary -kernel_obj directory and sets SYZ_DISABLE_SANDBOXING=yes under uid 0.
	require.NoError(t, os.WriteFile(filepath.Join(androidRoot, "out", "server_x86_64", "dist", "vmlinux.uncompressed"), []byte{0x7f, 'E', 'L', 'F', 0x02}, 0o644))
	fakeSym := filepath.Join(syzDir, "bin", "syz-symbolize")
	require.NoError(t, os.WriteFile(fakeSym, []byte(`#!/bin/sh
obj=""
for a in "$@"; do
  case "$a" in
    -kernel_obj=*) obj="${a#-kernel_obj=}" ;;
  esac
done
printf "ENV=%s\n" "${SYZ_DISABLE_SANDBOXING:-}"
ls "$obj" | sort
`), 0o755))
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws,
		"android", "symbolize", "-log", logPath, "-output", "-",
	}, &out, &errOut)
	require.NoError(t, err)
	liveOut := out.String()
	require.Contains(t, liveOut, "vmlinux\n")
	require.Contains(t, liveOut, "incrementalfs.ko\n")
	if os.Geteuid() == 0 {
		require.Contains(t, liveOut, "ENV=yes\n")
	}
}

func TestProg2CExtractCreateImageAndCrush(t *testing.T) {
	ws := setupFakeWorkspace(t)
	androidRoot := filepath.Join(ws, ".workdir", "kernel", "android")
	writeFakeAndroidTree(t, androidRoot)
	writeFakeDebianImage(t, ws)
	syzDir := filepath.Join(ws, ".workdir", "syzkaller")
	writeFakeSyzDir(t, syzDir, false)

	// prog2c dry-run
	progPath := filepath.Join(ws, ".workdir", "repro", "repro.syz")
	require.NoError(t, os.MkdirAll(filepath.Dir(progPath), 0o755))
	require.NoError(t, os.WriteFile(progPath, []byte("# {\"procs\":2,\"sandbox\":\"android\"}\ngetpid()\n"), 0o644))
	var out, errOut bytes.Buffer
	err := cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "prog2c", "-file", progPath, "-output", "-",
	}, &out, &errOut)
	require.NoError(t, err)
	require.Contains(t, out.String(), "syz-prog2c -os=linux -arch=amd64")
	require.Contains(t, out.String(), "-sandbox=android")

	// BuildExecprogFlags merges header and overrides.
	hdr := repro.ParseHeader(`# {"procs":4,"repeat":true,"sandbox":"android","threaded":true}`)
	flags := android.BuildExecprogFlags("linux", "arm64", &android.ExecOpts{
		Procs:   8,
		Repeat:  1,
		Sandbox: "none",
		Enable:  "all",
	}, hdr, false, false, false, nil)
	require.Contains(t, flags, "-os=linux")
	require.Contains(t, flags, "-arch=arm64")
	require.Contains(t, flags, "-procs=4")
	require.Contains(t, flags, "-repeat=0")
	require.Contains(t, flags, "-sandbox=android")
	require.Contains(t, flags, "-threaded=true")

	// create-image debian reuse
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "android", "create-image",
	}, &out, &errOut)
	require.NoError(t, err)
	require.Contains(t, out.String(), "reusing Debian rootfs")

	// create-image initramfs dry-run
	fakeBB := filepath.Join(ws, "busybox")
	require.NoError(t, os.WriteFile(fakeBB, []byte("#!/bin/sh\n"), 0o755))
	out.Reset()
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "-dry-run",
		"android", "create-image", "-mode", "initramfs",
		"-busybox", fakeBB, "-module", "incrementalfs.ko",
	}, &out, &errOut)
	require.NoError(t, err)
	require.Contains(t, out.String(), "pack BusyBox initramfs")
	require.Contains(t, out.String(), "modules=1")

	// crush rejects unreplaced placeholders
	badCfg := filepath.Join(ws, ".workdir", "repro", "repro.cfg")
	require.NoError(t, os.WriteFile(badCfg, []byte(`{"target":"linux/amd64","workdir":"__WORKDIR__","syzkaller":"__SYZKALLER__"}`), 0o644))
	err = cli.Execute(context.Background(), []string{
		"-workspace", ws, "android", "crush", "-config", badCfg, progPath,
	}, &out, &errOut)
	require.Error(t, err)
	require.Equal(t, proc.ExitUsage, proc.ExitCode(err))
	require.Contains(t, err.Error(), "__WORKDIR__")
}
