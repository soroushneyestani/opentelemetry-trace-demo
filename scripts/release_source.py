"""Build or verify an OpenTelemetry Trace Demo source ZIP from a reviewed Git commit."""

import argparse
from hashlib import sha256
import os
from pathlib import Path
import re
import subprocess
import sys
from tempfile import TemporaryDirectory
from zipfile import BadZipFile, ZIP_STORED, ZipFile, ZipInfo


ROOT = Path(__file__).resolve().parents[1]
VERSION = "v0.1.0"
ARCHIVE_NAME = f"otel-trace-demo-{VERSION}-source.zip"
MANIFEST_NAME = "SHA256SUMS.txt"
ZIP_TIMESTAMP = (1980, 1, 1, 0, 0, 0)

PUBLIC_FILES = frozenset({
    ".dockerignore",
    ".gitattributes",
    ".github/workflows/ci.yml",
    ".gitignore",
    "CHANGELOG.md",
    "cmd/trace-demo/config.go",
    "cmd/trace-demo/config_test.go",
    "cmd/trace-demo/main.go",
    "compose.yaml",
    "Dockerfile",
    "docs/adr/0001-tracing-boundary.md",
    "docs/ARCHITECTURE.md",
    "docs/COMPOSE.md",
    "docs/COVER.md",
    "docs/DATABASE_TRACING.md",
    "docs/ERROR_HANDLING.md",
    "docs/INSTAGRAM_EN.md",
    "docs/INSTAGRAM_FA.md",
    "docs/INSTRUMENTATION.md",
    "docs/JAEGER_GUIDE.md",
    "docs/LEARNING_FA.md",
    "docs/LINKEDIN_DE.md",
    "docs/measurements/v0.1.0-baseline.json",
    "docs/PERFORMANCE.md",
    "docs/PORTFOLIO_EN.md",
    "docs/README.md",
    "docs/RELEASE_EVIDENCE.md",
    "docs/releases/v0.1.0.md",
    "docs/REPRODUCIBILITY.md",
    "docs/SECURITY.md",
    "docs/SPEC.md",
    "docs/TESTING.md",
    "docs/TRACE_CONTEXT.md",
    "docs/TRACE_MODEL.md",
    "docs/WEBSITE_EN.md",
    "go.mod",
    "go.sum",
    "infra/collector.yaml",
    "internal/demo/http.go",
    "internal/demo/http_test.go",
    "internal/demo/store.go",
    "internal/telemetry/telemetry.go",
    "internal/telemetry/telemetry_test.go",
    "LICENSE",
    "README.md",
    "scripts/benchmark.py",
    "scripts/release_source.py",
    "scripts/verify.ps1",
    "scripts/verify_stack.py",
    "THIRD_PARTY_NOTICES.md",
})
PRIVATE_FILES = frozenset({"AGENTS.md", "PROJECT_STATE.json", "docs/EVIDENCE.md", "docs/TASKS.md"})


def git(*arguments: str) -> bytes:
    result = subprocess.run(
        ["git", "--no-replace-objects", "-c", f"safe.directory={ROOT.as_posix()}", *arguments],
        cwd=ROOT,
        capture_output=True,
        env={**os.environ, "GIT_NO_LAZY_FETCH": "1"},
        check=False,
    )
    if result.returncode:
        raise ValueError(f"git {arguments[0]} failed with exit {result.returncode}")
    return result.stdout


def reviewed_blobs(commit: str) -> dict[str, tuple[int, bytes]]:
    resolved = git("rev-parse", "--verify", f"{commit}^{{commit}}").decode("ascii").strip()
    if resolved != commit:
        raise ValueError("the requested ID is not the exact reviewed commit")

    tracked = {}
    for record in git("ls-tree", "--full-tree", "-rz", commit).split(b"\0")[:-1]:
        metadata, raw_name = record.split(b"\t", 1)
        mode, kind, blob = metadata.decode("ascii").split()
        name = raw_name.decode("utf-8", errors="surrogateescape")
        if kind != "blob" or mode not in {"100644", "100755"}:
            raise ValueError("the reviewed tree contains a symlink, submodule, or other nonregular entry")
        if name in tracked:
            raise ValueError("the reviewed tree contains a duplicate path")
        tracked[name] = (int(mode, 8), blob)

    unknown = tracked.keys() - PUBLIC_FILES - PRIVATE_FILES
    if unknown:
        raise ValueError(f"the reviewed tree contains {len(unknown)} paths outside the release scope")
    missing = PUBLIC_FILES - tracked.keys()
    if missing:
        raise ValueError(f"the reviewed tree lacks required files {', '.join(sorted(missing))}")

    return {name: (tracked[name][0], git("cat-file", "blob", tracked[name][1])) for name in sorted(PUBLIC_FILES)}


def write_archive(path: Path, commit: str, files: dict[str, tuple[int, bytes]]) -> None:
    # Stored entries avoid compression-library differences between systems.
    with ZipFile(path, "w", compression=ZIP_STORED) as archive:
        archive.comment = commit.encode("ascii")
        for name, (mode, data) in files.items():
            entry = ZipInfo(name, date_time=ZIP_TIMESTAMP)
            entry.create_system = 3
            entry.external_attr = mode << 16
            archive.writestr(entry, data)


def check_archive(path: Path, commit: str, files: dict[str, tuple[int, bytes]]) -> str:
    with path.open("rb") as stream:
        with ZipFile(stream) as archive:
            if archive.comment != commit.encode("ascii") or archive.namelist() != list(files):
                raise ValueError("ZIP provenance or entries do not match the reviewed commit")
            for name, (mode, expected) in files.items():
                entry = archive.getinfo(name)
                if (entry.create_system != 3 or entry.external_attr != mode << 16
                        or entry.compress_type != ZIP_STORED or entry.date_time != ZIP_TIMESTAMP
                        or entry.flag_bits or entry.extra or entry.comment
                        or entry.file_size != len(expected) or entry.compress_size != len(expected)):
                    raise ValueError(f"ZIP metadata does not match the release format for {name}")
                # Reading through ZipFile validates the entry's CRC before comparing the blob.
                if archive.read(entry) != expected:
                    raise ValueError(f"ZIP content differs from the reviewed commit for {name}")
        stream.seek(0)
        return sha256(stream.read()).hexdigest()


def checksum_file(digest: str) -> bytes:
    return f"{digest}  {ARCHIVE_NAME}\n".encode("ascii")


def build(directory: Path, commit: str, files: dict[str, tuple[int, bytes]]) -> str:
    if directory.resolve() != directory:
        raise ValueError("the release directory must be on its ordinary repository-local path")
    directory.mkdir(parents=True, exist_ok=True)
    with TemporaryDirectory(dir=directory, prefix=".source-") as temporary:
        staged_archive = Path(temporary) / ARCHIVE_NAME
        staged_manifest = Path(temporary) / MANIFEST_NAME
        write_archive(staged_archive, commit, files)
        digest = check_archive(staged_archive, commit, files)
        staged_manifest.write_bytes(checksum_file(digest))

        pairs = ((staged_archive, directory / ARCHIVE_NAME), (staged_manifest, directory / MANIFEST_NAME))
        for staged, final in pairs:
            if final.is_symlink() or (final.exists() and final.read_bytes() != staged.read_bytes()):
                raise ValueError(f"existing {final.name} differs from the reviewed release output")
        for staged, final in pairs:
            if not final.exists():
                staged.replace(final)
    return digest


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    subcommands = parser.add_subparsers(dest="mode", required=True)
    for mode in ("build", "verify"):
        command = subcommands.add_parser(mode)
        command.add_argument("commit", help="full lowercase Git SHA of the reviewed source")
        if mode == "verify":
            command.add_argument("--archive", type=Path, help="ZIP to verify instead of the local build output")
            command.add_argument("--manifest", type=Path, help="checksum manifest next to the ZIP by default")
    args = parser.parse_args()
    if re.fullmatch(r"[0-9a-f]{40}", args.commit) is None:
        parser.error("commit must be a full lowercase 40-character Git commit ID")

    directory = ROOT / "bin" / "release" / VERSION / args.commit
    try:
        files = reviewed_blobs(args.commit)
        if args.mode == "build":
            archive = directory / ARCHIVE_NAME
            digest = build(directory, args.commit, files)
            print(f"Archive {archive.relative_to(ROOT).as_posix()}")
        else:
            archive = args.archive or (directory / ARCHIVE_NAME)
            manifest = args.manifest or archive.with_name(MANIFEST_NAME)
            digest = check_archive(archive, args.commit, files)
            if manifest.read_bytes() != checksum_file(digest):
                raise ValueError("SHA256SUMS.txt does not match the verified source ZIP")
        print(f"Verified {len(files)} files from Git commit {args.commit}")
        print(f"SHA-256 {digest}")
    except (BadZipFile, OSError, ValueError) as error:
        print(f"Source package verification failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
