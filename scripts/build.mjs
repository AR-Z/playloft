// Builds the interface, then the Windows and Linux hosts that contain it, into release/.
// Needs Node and Go. Run from anywhere: node scripts/build.mjs
import { execFileSync, execSync } from "node:child_process";
import { copyFileSync, cpSync, existsSync, mkdirSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const web = join(root, "web");
const host = join(root, "host");
const release = join(root, "release");
const run = (cmd, cwd) => execSync(cmd, { cwd, stdio: "inherit" });

if (!existsSync(join(web, "node_modules"))) run("npm ci", web);
run("npm run build", web);
run("go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico icons/tray.ico -o icon_windows_amd64.syso", host);

// FFmpeg converts formats that a device can't play. Windows gets a copy; Linux has it as a package.
const tools = join(root, "tools");
const ffmpeg = join(tools, "node_modules", "ffmpeg-static");
if (!existsSync(join(ffmpeg, "ffmpeg.exe")))
  execSync("npm ci", { cwd: tools, stdio: "inherit", env: { ...process.env, npm_config_platform: "win32", npm_config_arch: "x64" } });

rmSync(release, { recursive: true, force: true });
mkdirSync(release);
const build = (os, arch, out, extra = "") =>
  execFileSync("go", ["build", "-trimpath", "-ldflags", `-s -w ${extra}`, "-o", out, "."], {
    cwd: host,
    stdio: "inherit",
    env: { ...process.env, GOOS: os, GOARCH: arch, CGO_ENABLED: "0" },
  });

// windowsgui keeps a console window from opening behind the app.
const windows = join(release, "playloft-windows");
mkdirSync(windows);
build("windows", "amd64", join(windows, "Playloft.exe"), "-H windowsgui");
copyFileSync(join(ffmpeg, "ffmpeg.exe"), join(windows, "ffmpeg.exe"));
copyFileSync(join(ffmpeg, "ffmpeg.exe.LICENSE"), join(windows, "ffmpeg-license.txt"));
for (const arch of ["amd64", "arm64"]) {
  const name = `playloft-linux-${arch}`;
  const dir = join(release, name);
  mkdirSync(dir);
  build("linux", arch, join(dir, "playloft"));
  cpSync(join(root, "packaging", "linux", "install.sh"), join(dir, "install.sh"));
  cpSync(join(host, "icons", "tray.png"), join(dir, "playloft.png"));
  execFileSync("tar", ["-czf", `${name}.tar.gz`, name], { cwd: release, stdio: "inherit" });
  rmSync(dir, { recursive: true });
}
console.log(`\nDone. Everything is in ${release}`);
