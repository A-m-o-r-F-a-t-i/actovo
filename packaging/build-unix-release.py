#!/usr/bin/env python3
"""Build native Unix release payloads; never start services or alter the host install."""
from __future__ import annotations
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import re
import shutil
import subprocess
import tarfile
import tempfile
from datetime import datetime, timezone

ROOT = Path(__file__).resolve().parents[1]
PRODUCT = "ACTOVO"
LICENSE_ID = "Apache-2.0"


def run(*args: str, env: dict[str, str] | None = None, cwd: Path = ROOT) -> str:
    return subprocess.check_output(args, cwd=cwd, env=env, text=True, stderr=None).strip()


def digest(path: Path) -> str:
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def checksum(path: Path) -> None:
    path.with_name(path.name+'.sha256').write_text(f'{digest(path)}  {path.name}\n', encoding='utf-8')


def linux_packages(stage: Path, output: Path, version: str, arch: str) -> list[Path]:
    with tempfile.TemporaryDirectory(prefix='workbench-packages-') as temporary:
        temp = Path(temporary)
        package = temp/'package'
        (package/'usr/bin').mkdir(parents=True)
        shutil.copy2(stage/'bin/actovo', package/'usr/bin/actovo')
        shutil.copy2(stage/'bin/actovo-migrate', package/'usr/bin/actovo-migrate')
        shutil.copytree(stage/'share/actovo', package/'usr/share/actovo')
        service = package/'usr/lib/systemd/user/actovo.service'
        service.parent.mkdir(parents=True)
        shutil.copy2(ROOT/'packaging/linux/actovo.service', service)
        documentation = package/'usr/share/doc/actovo-workbench'
        documentation.mkdir(parents=True)
        shutil.copy2(ROOT/'LICENSE', documentation/'copyright')
        (documentation/'README').write_text(
            'ACTOVO\n\nThe package installs the runtime and core Skills. '
            'It does not start a service or change existing user configuration.\n'
            'Run actovo --version to inspect the build. Use the release install.sh '
            'for interactive service/tunnel configuration. Existing ~/.actovo data is retained.\n', encoding='utf-8')
        control = package/'DEBIAN'
        control.mkdir()
        (control/'control').write_text(
            f'Package: actovo-workbench\nVersion: {version}\nArchitecture: {arch}\n'
            'Maintainer: ACTOVO contributors\nSection: devel\nPriority: optional\n'
            'Homepage: https://github.com/A-m-o-r-F-a-t-i/actovo\n'
            'Description: ACTOVO MCP runtime\n Local tool runtime with tasks, approvals and recoverable execution.\n', encoding='utf-8')
        deb = output/f'actovo-workbench_{version}_{arch}.deb'
        run('dpkg-deb','--build','--root-owner-group',str(package),str(deb))
        if run('dpkg-deb','--field',str(deb),'Architecture') != arch:
            raise RuntimeError('Debian package architecture mismatch')
        extracted = temp/'deb-extracted'
        run('dpkg-deb','--extract',str(deb),str(extracted))
        if digest(extracted/'usr/bin/actovo') != digest(stage/'bin/actovo'):
            raise RuntimeError('Debian package changed the verified runtime')
        rpmarch = 'x86_64' if arch == 'amd64' else 'aarch64'
        rpmtop = temp/'rpm'
        for directory in ['BUILD','BUILDROOT','RPMS','SOURCES','SPECS','SRPMS']:
            (rpmtop/directory).mkdir(parents=True)
        spec = rpmtop/'SPECS/actovo-workbench.spec'
        spec.write_text(f'''%global debug_package %{{nil}}
%global __os_install_post %{{nil}}
Name: actovo-workbench
Version: {version}
Release: 1
Summary: ACTOVO MCP runtime
License: {LICENSE_ID}
URL: https://github.com/A-m-o-r-F-a-t-i/actovo
BuildArch: {rpmarch}
AutoReqProv: no
%description
ACTOVO runtime and core Skills. No service is started automatically.
%install
mkdir -p "%{{buildroot}}/usr"
cp -a "{package}/usr/." "%{{buildroot}}/usr/"
%files
%defattr(-,root,root,-)
/usr/bin/actovo
/usr/bin/actovo-migrate
/usr/share/actovo
/usr/share/doc/actovo-workbench
/usr/lib/systemd/user/actovo.service
''', encoding='utf-8')
        run('rpmbuild','-bb','--define',f'_topdir {rpmtop}','--target',rpmarch,str(spec))
        built = list((rpmtop/'RPMS').rglob('*.rpm'))
        if len(built) != 1:
            raise RuntimeError('RPM builder returned an unexpected asset set')
        rpm = output/f'actovo-workbench-{version}-1.{rpmarch}.rpm'
        shutil.copy2(built[0],rpm)
        if run('rpm','-qp','--queryformat','%{NAME} %{VERSION} %{ARCH} %{LICENSE}',str(rpm)) != f'actovo-workbench {version} {rpmarch} {LICENSE_ID}':
            raise RuntimeError('RPM metadata mismatch')
        return [deb,rpm]


def headless_unix_packages(
    stage: Path, output: Path, platform_name: str, arch: str, version: str, commit: str, verify_musl: bool
) -> None:
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='actovo-headless-') as temporary:
        root = Path(temporary) / 'core'
        binaries = root / 'bin'
        resources = root / 'share/actovo'
        services = resources / 'services'
        binaries.mkdir(parents=True)
        services.mkdir(parents=True)
        shutil.copy2(stage / 'bin/actovo', binaries / 'actovo')
        shutil.copy2(stage / 'bin/actovo-migrate', binaries)
        shutil.copytree(stage / 'share/actovo/core-skills', resources / 'core-skills')
        for name in ('LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'):
            shutil.copy2(ROOT / name, resources)
        shutil.copy2(ROOT / 'packaging/core/config.example.toml', resources)
        assets = []
        musl_verified = False
        if platform_name == 'darwin':
            prefix = '/usr/local/actovo-core'
            for label, daemon in [('io.actovo.core', False), ('io.actovo.core.daemon', True)]:
                plist = {
                    'Label': label,
                    'ProgramArguments': [f'{prefix}/bin/actovo', 'serve'],
                    'RunAtLoad': True,
                }
                if daemon:
                    plist['UserName'] = 'actovo'
                    plist['ProgramArguments'] += ['--config', '/etc/actovo/config.toml']
                with (services / (label + '.plist')).open('wb') as stream:
                    plistlib.dump(plist, stream)
            pkg = output / f'ACTOVO-Core-Setup-macos-{arch}-v{version}.pkg'
            run('pkgbuild', '--root', str(root), '--identifier', 'io.actovo.core',
                '--version', version, '--install-location', prefix, str(pkg))
            assets.append(pkg)
        else:
            (services / 'actovo.service').write_text(
                '[Unit]\nDescription=ACTOVO Core\nAfter=network.target\n\n'
                '[Service]\nType=simple\nUser=actovo\n'
                'ExecStart=/usr/local/bin/actovo serve --config /etc/actovo/config.toml\n'
                '\n[Install]\nWantedBy=multi-user.target\n',
                encoding='utf-8',
            )
        platform_label = 'macos' if platform_name == 'darwin' else platform_name
        def archive_variant(variant: str) -> None:
            archive = output / f'ACTOVO-Core-{platform_label}-{arch}{variant}-v{version}.tar.gz'
            with tarfile.open(archive, 'w:gz') as tar:
                tar.add(binaries, arcname='bin')
                tar.add(root / 'share', arcname='share')
            assets.append(archive)

        archive_variant('')
        if platform_name == 'linux' and verify_musl:
            packaged = json.loads(run(
                'docker', 'run', '--rm', '--network', 'none',
                '--mount', f'type=bind,source={root},target=/payload,readonly',
                'alpine:3.23', '/payload/bin/actovo', 'version', '--json',
            ))
            if (packaged['version'], packaged['commit'], packaged['platform']) != (version, commit[:12], f'linux/{arch}'):
                raise RuntimeError(f'Alpine Core identity mismatch: {packaged}')
            musl_verified = True
            archive_variant('-musl')
        for asset in assets:
            checksum(asset)
        report = {
            'version': version, 'commit': commit, 'platform': f'{platform_name}/{arch}',
            'product_name': 'ACTOVO Core', 'native_execution': 'passed', 'musl_execution': musl_verified,
            'assets': {asset.name: digest(asset) for asset in assets},
        }
        (output / f'verification-core-{platform_name}-{arch}.json').write_text(
            json.dumps(report, indent=2) + '\n', encoding='utf-8',
        )


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument('--os', choices=['linux','darwin'], required=True)
    parser.add_argument('--arch', choices=['amd64','arm64'], required=True)
    parser.add_argument('--commit', required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--headless-output', type=Path, help='Build ACTOVO Core archives and native installers')
    parser.add_argument('--verify-musl', action='store_true', help='Verify the static Linux payload in Alpine')
    parser.add_argument('--android-core', action='store_true', help='Build the Android Core payload without desktop migration tools')
    args = parser.parse_args()
    if args.verify_musl and (args.os != 'linux' or args.headless_output is None):
        parser.error('--verify-musl requires Linux headless packaging')
    if args.android_core and args.headless_output is not None:
        parser.error('--android-core excludes desktop headless installers')
    if args.android_core and (args.os, args.arch) != ('linux', 'arm64'):
        parser.error('--android-core requires linux/arm64')
    native_os = 'darwin' if platform.system() == 'Darwin' else platform.system().lower()
    native_arch = {'x86_64':'amd64','aarch64':'arm64','arm64':'arm64'}.get(platform.machine().lower())
    if (native_os,native_arch) != (args.os,args.arch):
        raise RuntimeError('Native payload validation requires the matching OS and architecture')
    commit = run('git','rev-parse','HEAD')
    if not re.fullmatch('[a-f0-9]{40}',args.commit) or commit != args.commit:
        raise RuntimeError('Build checkout is not the resolved source commit')
    if run('git','status','--porcelain'):
        raise RuntimeError('Release requires a clean source checkout')
    version = run('go','run','./tools/release','version')
    output = args.output.resolve()
    output.mkdir(parents=True,exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='workbench-unix-') as temporary:
        stage = Path(temporary)/'stage'
        (stage/'bin').mkdir(parents=True)
        environment = dict(os.environ,CGO_ENABLED='0',GOOS=args.os,GOARCH=args.arch)
        date = datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
        flags = f'-s -w -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.Commit={commit} -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.BuildDate={date}'
        binary = stage/'bin/actovo'
        go_tags = ['-tags', 'actovo_android'] if args.android_core else []
        run('go','build','-trimpath',*go_tags,'-ldflags',flags,'-o',str(binary),'./cmd/actovo',env=environment)
        if not args.android_core:
            run('go','build','-trimpath','-ldflags','-s -w','-o',str(stage/'bin/actovo-migrate'),'./cmd/actovo-migrate',env=environment)
        run('python3',str(ROOT/'packaging/build-core-skill-bundle.py'),'--output',str(stage/'share/actovo/core-skills'))
        for name in ('LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md'):
            shutil.copy2(ROOT / name, stage / 'share/actovo')
        if digest(stage/'share/actovo/LICENSE') != digest(ROOT/'LICENSE'):
            raise RuntimeError('License was not preserved in the package')
        info = json.loads(run(str(binary),'version','--json'))
        if (info.get('product_name'),info['version'],info['commit'],info['platform']) != (PRODUCT,version,commit[:12],f'{args.os}/{args.arch}'):
            raise RuntimeError(f'Actual packaged runtime identity mismatch: {info}')
        home = Path(temporary)/'home';home.mkdir()
        env = dict(environment,ACTOVO_HOME=str(home),ACTOVO_DEFAULT_DIR=str(home))
        for _ in range(2):
            run(str(binary),'skill','bootstrap','--bundle',str(stage/'share/actovo/core-skills'),env=env)
        archive = output/f'actovo_{args.os}_{args.arch}.tar.gz'
        with tarfile.open(archive,'w:gz') as tar:
            tar.add(stage/'bin',arcname='bin')
            tar.add(stage/'share',arcname='share')
        assets = [archive]
        if args.headless_output is not None:
            headless_unix_packages(stage, args.headless_output.resolve(), args.os, args.arch, version, commit, args.verify_musl)
        if args.os == 'linux' and not args.android_core:
            assets.extend(linux_packages(stage,output,version,args.arch))
        for asset in assets:checksum(asset)
        report = {'product_name':PRODUCT,'version':version,'commit':commit,'platform':f'{args.os}/{args.arch}',
                  'native_execution':'passed','core_skill_bootstrap':'passed','package_installation':'not_run','license':LICENSE_ID,
                  'assets':{asset.name:digest(asset) for asset in assets}}
        (output/f'verification-{args.os}-{args.arch}.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
        print(json.dumps(report,ensure_ascii=False))

if __name__ == '__main__':
    main()
