"""从已核验的发布文件生成各包管理器清单。"""

import argparse
import hashlib
import json
from pathlib import Path
import re
from string import Template


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--dist", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--repository", required=True)
    parser.add_argument("--tag", required=True)
    options = parser.parse_args()
    if not re.fullmatch(r"v\d+\.\d+\.\d+", options.tag):
        parser.error("要求 vMAJOR.MINOR.PATCH 标签")
    if not re.fullmatch(r"[\w.-]+/[\w.-]+", options.repository):
        parser.error("仓库名应为 owner/repo")
    version = options.tag[1:]
    homepage = f"https://github.com/{options.repository}"
    base = f"{homepage}/releases/download/{options.tag}"

    def asset(name):
        checksum = (options.dist / f"{name}.sha256").read_text().split()[0]
        with (options.dist / name).open("rb") as stream:
            actual = hashlib.file_digest(stream, "sha256").hexdigest()
        if checksum.lower() != actual:
            raise ValueError(f"SHA-256 不一致: {name}")
        return f"{base}/{name}", actual

    def write(relative, contents):
        outfile = options.output / relative
        outfile.parent.mkdir(parents=True, exist_ok=True)
        outfile.write_text(contents, encoding="utf-8", newline="\n")

    arches = (("amd64", "x64", "64bit", "intel", "x86_64"), ("arm64", "arm64", "arm64", "arm", "aarch64"))
    scoop = {
        "version": version, "description": "ACTOVO MCP Core CLI", "homepage": homepage, "license": "Apache-2.0",
        "architecture": {}, "bin": [["actovo-core.exe", "actovo"], "actovo-migrate.exe"],
    }
    winget = [
        "# yaml-language-server: $schema=https://aka.ms/winget-manifest.singleton.1.6.0.schema.json",
        "PackageIdentifier: ACTOVO.Workbench", f"PackageVersion: {version}", "PackageLocale: en-US",
        "Publisher: ACTOVO", "PackageName: ACTOVO Workbench", "License: Apache-2.0",
        f"PackageUrl: {homepage}", f"LicenseUrl: {homepage}/blob/{options.tag}/LICENSE",
        "ShortDescription: MCP desktop workbench", "InstallerType: inno", "Installers:",
    ]
    cask = [
        'cask "actovo-preview" do', f'  version "{version}"', '  name "ACTOVO Workbench"',
        '  desc "MCP desktop workbench"', f'  homepage "{homepage}"',
    ]
    formula = [
        'class ActovoCli < Formula', '  desc "ACTOVO MCP Core CLI"', f'  homepage "{homepage}"',
        f'  version "{version}"', '  license "Apache-2.0"',
    ]
    aur = {"version": version, "homepage": homepage}
    for goarch, winget_arch, scoop_arch, brew_arch, aur_arch in arches:
        setup_url, setup_hash = asset(f"ACTOVO-Setup-windows-{goarch}-{options.tag}.exe")
        winget.extend([
            f"- Architecture: {winget_arch}", f"  InstallerUrl: {setup_url}", f"  InstallerSha256: {setup_hash}",
            "  AppsAndFeaturesEntries:", "  - ProductCode: '{E9938416-4C31-4374-A819-D7EE3B0CDB43}_is1'",
        ])
        zip_url, zip_hash = asset(f"actovo_windows_{goarch}.zip")
        scoop["architecture"][scoop_arch] = {"url": zip_url, "hash": zip_hash}
        dmg_url, dmg_hash = asset(f"ACTOVO-Workbench-macos-{goarch}-{options.tag}.dmg")
        cask.extend([f"  on_{brew_arch} do", f'    url "{dmg_url}"', f'    sha256 "{dmg_hash}"', "  end"])
        mac_url, mac_hash = asset(f"actovo_darwin_{goarch}.tar.gz")
        formula.extend([f"  on_{brew_arch} do", f'    url "{mac_url}"', f'    sha256 "{mac_hash}"', "  end"])
        aur[f"url_{aur_arch}"], aur[f"hash_{aur_arch}"] = asset(f"actovo_linux_{goarch}.tar.gz")

    cask.extend(['  app "ACTOVO.app"', "end"])
    formula.extend([
        "  depends_on :macos", "  def install", '    bin.install Dir["bin/*"]',
        '    (share/"actovo").install Dir["share/actovo/*"]', "  end",
        "  test do", '    assert_match version.to_s, shell_output("#{bin}/actovo version")', "  end", "end",
    ])
    winget.extend(["ManifestType: singleton", "ManifestVersion: 1.6.0"])
    for relative, lines in (
        ("homebrew/Casks/actovo-preview.rb", cask), ("homebrew/Formula/actovo-cli.rb", formula),
        ("winget/ACTOVO.Workbench.yaml", winget),
    ):
        write(relative, "\n".join(lines) + "\n")
    write("scoop/actovo.json", json.dumps(scoop, indent=2) + "\n")
    linux = Path(__file__).with_name("linux")
    template = (linux / "PKGBUILD.in").read_text()
    service = (linux / "actovo.service").read_text()
    aur["service_hash"] = hashlib.sha256(service.encode("utf-8")).hexdigest()
    write("aur/PKGBUILD", Template(template).substitute(aur))
    write("aur/actovo.service", service)


if __name__ == "__main__":
    main()
