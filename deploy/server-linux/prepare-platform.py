#!/usr/bin/env python3
"""CI 固定上游提交的最小接线；拒绝污染本地已有 platform 工作树。"""
import argparse
from pathlib import Path
import subprocess
import xml.etree.ElementTree as ET

UPSTREAM_COMMIT = '79bd1db16fe52595099dfe34da53dc026a620843'
NS = {'m': 'http://maven.apache.org/POM/4.0.0'}


def wire(directory):
    commit = subprocess.check_output(['git', '-C', str(directory), 'rev-parse', 'HEAD'], text=True).strip()
    if commit != UPSTREAM_COMMIT:
        raise RuntimeError('Unexpected upstream commit; audit and update pin explicitly')
    if subprocess.check_output(['git', '-C', str(directory), 'status', '--porcelain'], text=True).strip():
        raise RuntimeError('Refusing to edit a dirty upstream checkout; CI requires a fresh pinned checkout')
    pom = directory / 'pom.xml'
    parsed = ET.parse(pom)
    if parsed.find('m:properties/m:revision', NS).text != '6.0.0':
        raise RuntimeError('Unexpected parent revision')
    text = pom.read_text(encoding='utf-8')
    if text.count('</modules>') != 1:
        raise RuntimeError('Unexpected reactor structure')
    pom.write_text(text.replace('</modules>', '    <module>../platform-drive</module>\n    </modules>'), encoding='utf-8')
    admin = directory / 'ruoyi-admin/pom.xml'
    text = admin.read_text(encoding='utf-8')
    if '<dependencies>' not in text:
        raise RuntimeError('Missing admin dependencies')
    text = text.replace('<dependencies>', '''<dependencies>
        <dependency><groupId>org.postgresql</groupId><artifactId>postgresql</artifactId></dependency>
        <dependency><groupId>org.dromara</groupId><artifactId>easyshare-drive</artifactId><version>${revision}</version></dependency>''', 1)
    admin.write_text(text, encoding='utf-8')


def verify_reports(directory):
    reports = list(directory.glob('TEST-*.xml'))
    if not reports:
        raise RuntimeError('No Java Surefire reports; Java was NOT tested')
    executed = failures = 0
    for path in reports:
        suite = ET.parse(path).getroot()
        executed += int(suite.get('tests', 0)) - int(suite.get('skipped', 0))
        failures += int(suite.get('failures', 0)) + int(suite.get('errors', 0))
    if executed < 1 or failures:
        raise RuntimeError(f'Java regression invalid: executed={executed}, failures={failures}')
    print(f'Java regression: {executed} executed, 0 failures/errors')


if __name__ == '__main__':
    p = argparse.ArgumentParser()
    p.add_argument('--platform', type=Path)
    p.add_argument('--reports', type=Path)
    a = p.parse_args()
    if bool(a.platform) == bool(a.reports):
        p.error('choose exactly one of --platform or --reports')
    wire(a.platform) if a.platform else verify_reports(a.reports)
