#!/usr/bin/env python3
"""Check the ACTOVO identity across the build and distribution entry points."""
from pathlib import Path
import re
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[2]
PRODUCT = 'ACTOVO Workbench'

def text(path: str) -> str:
    return (ROOT/path).read_text(encoding='utf-8-sig')

def main() -> None:
    build = text('internal/buildinfo/buildinfo.go')
    version = re.search(r'const Version = "([^"]+)"',build).group(1)
    assert (ROOT/f'docs/releases/v{version}.md').is_file()
    assert f'const ProductName = "{PRODUCT}"' in build
    panel = ET.fromstring(text('desktop/windows/control-panel/Actovo.Workbench.csproj'))
    for tag in ['Product','AssemblyTitle']:
        assert panel.findtext(f'.//{tag}') == PRODUCT, tag
    assert 'internal/buildinfo/buildinfo.go' in panel.findtext('.//_VersionSource')
    assert '$(_VersionSource)' in panel.findtext('.//Version')
    assert panel.findtext('.//AssemblyName') == 'ACTOVO.Workbench'
    assert f'Title="{PRODUCT}"' in text('desktop/windows/control-panel/ExecutionWindow.xaml')
    assert f'Text="{PRODUCT}"' in text('desktop/windows/control-panel/MainWindow.xaml')
    setup = text('packaging/windows/Actovo.iss')
    assert f'AppName={PRODUCT}\n' in setup
    assert 'D6788C7A-4104-48D4-B5C3-F4858B5606EA' in setup
    assert '#define AppInstallRoot "{localappdata}\\Programs\\ACTOVO"' in setup
    assert 'DefaultDirName={#AppInstallRoot}' in setup
    for field in ('AppPublisherURL','AppSupportURL','AppUpdatesURL'):
        assert re.search(rf'^{field}=https://github.com/A-m-o-r-F-a-t-i/actovo(?:/|$)',setup,re.MULTILINE), field
    assert '"ACTOVO-Setup-windows-amd64-v" + AppVersion' in setup and '"ACTOVO-Setup-windows-arm64-v" + AppVersion' in setup
    android_strings = ET.fromstring(text('mobile/android/app/src/main/res/values/strings.xml'))
    android_values = {item.attrib['name']: item.text for item in android_strings.findall('string')}
    assert android_values['app_name'] == PRODUCT
    android_app = text('mobile/android/app/src/main/java/io/github/amorfati/actovo/ui/WorkbenchApp.kt')
    assert 'Text("ACTOVO ${BuildConfig.PRODUCT_VERSION}"' in android_app
    android_build = text('mobile/android/app/build.gradle.kts')
    assert 'applicationId = "io.github.amorfati.actovo"' in android_build
    mac = text('packaging/macos/build-app.sh')
    for key in ['CFBundleName','CFBundleDisplayName']:
        assert re.search(rf'<key>{key}</key>\s*<string>{PRODUCT}</string>',mac), key
    assert 'BUNDLE_ID="io.github.amorfati.actovo"' in mac
    assert 'APP_DIR="$OUTPUT_DIR/ACTOVO.app"' in mac
    for path in ['internal/httpx/status_page.html','internal/httpx/oauth_authorize_page.html']:
        assert PRODUCT in text(path)
    for language in ['en','zh-Hans']:
        assert PRODUCT in text(f'desktop/macos/ActovoApp/Resources/{language}.lproj/Localizable.strings')
    for path in ['README.md','README.zh-CN.md']:
        assert re.search(r'^# ACTOVO Workbench\b',text(path),re.MULTILINE), path
    installer = text('scripts/install/install.sh')
    assert 'A-m-o-r-F-a-t-i/actovo/releases' in installer
    assert 'ACTOVO Unix 安装与维护入口。' in installer
    publisher = text('scripts/release/publish-workbench.py')
    assert f"PRODUCT = '{PRODUCT}'" in publisher
    assert "REPOSITORY = 'A-m-o-r-F-a-t-i/actovo'" in publisher
    assert "return f'ACTOVO-Android-arm64-v{version}.apk'" in publisher
    assert "f'ACTOVO-Workbench-macos-{arch}-v{version}.dmg'" in publisher
    release_workflow = text('.github/workflows/workbench-release.yml')
    publish_workflow = text('.github/workflows/workbench-publish-existing.yml')
    assert f'run-name: {PRODUCT} ${{{{ inputs.ref || github.ref_name }}}}' in release_workflow
    assert f"expected_title=f'{PRODUCT} {{sha}}'" in publish_workflow
    assert f"'product_name':'{PRODUCT}'" in publish_workflow
    assert 'module github.com/A-m-o-r-F-a-t-i/actovo' in text('go.mod')
    print(f'{PRODUCT} {version}: distribution identities verified')

if __name__ == '__main__':
    main()
