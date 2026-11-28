"""Saved packaging destinations; defaults remain in the environment configs."""
import ipaddress
import json
from urllib.parse import urlsplit
import uuid


def endpoint(environment, address, content_url):
    if environment not in ('production', 'test', 'local'):
        raise ValueError('请选择正式服、测试服或本地服')
    try:
        value = ipaddress.ip_address(str(address).strip())
    except ValueError:
        raise ValueError('游戏服务器请填写 IPv4，不包含远程桌面端口') from None
    if (value.version != 4 or value.is_unspecified or value.is_multicast
            or int(value) == 0xffffffff or value.is_loopback != (environment == 'local')):
        raise ValueError('本地服使用回环 IPv4；正式服和测试服使用服务器 IPv4')
    url = str(content_url).strip()
    try:
        parsed = urlsplit(url)
        valid = (parsed.scheme in ('http', 'https') and parsed.hostname and
                 parsed.port != 0 and not parsed.username and not parsed.password and
                 not parsed.query and not parsed.fragment and not any(c.isspace() for c in url))
    except ValueError:
        valid = False
    if not valid:
        raise ValueError('活动资源 URL 必须是完整 HTTP/HTTPS 地址，不含账号、查询参数或片段')
    return str(value), url


def legacy_content_url(address):
    port = 18100 if address == '180.188.24.87' else 18101
    return 'http://' + address + ':' + str(port) + '/content/activities'


class AddressBook:
    def __init__(self, config_dir, write):
        self.path = config_dir / 'address-book.json'
        self.write = write

    def read(self, profiles):
        if self.path.is_file():
            data = json.loads(self.path.read_text(encoding='utf-8-sig'))
            if data.get('schema_version') != 1 or not isinstance(data.get('entries'), list):
                raise ValueError('地址簿格式不支持')
            return data
        names = {'production': '原正式服', 'test': '原测试服', 'local': '本地服'}
        rows = []
        for environment, profile in profiles.items():
            rows.append({'id': environment + '-original', 'environment': environment,
                         'name': names[environment], 'address': profile['address'],
                         'activity_content_url': profile['activity_content_url'], 'notes': ''})
        data = {'schema_version': 1, 'entries': rows}
        self.write(self.path, data)
        return data

    def save(self, request, profiles):
        environment = request.get('environment')
        address, url = endpoint(environment, request.get('address', ''),
                                request.get('activity_content_url', ''))
        name = str(request.get('name', '')).strip()
        notes = str(request.get('notes', '')).strip()
        if not name or len(name) > 80 or len(notes) > 500:
            raise ValueError('地址名称必填且不超过 80 字；备注不超过 500 字')
        data = self.read(profiles)
        identity = request.get('id')
        previous = next((row for row in data['entries'] if row['id'] == identity), None)
        if identity and (previous is None or previous['environment'] != environment):
            raise ValueError('保存的地址不存在或属于其他环境')
        row = {'id': identity or uuid.uuid4().hex, 'environment': environment,
               'name': name, 'address': address, 'activity_content_url': url, 'notes': notes}
        if previous is not None:
            data['entries'][data['entries'].index(previous)] = row
        else:
            data['entries'].append(row)
        self.write(self.path, data)
        return row

    def find(self, identity, profiles):
        row = next((row for row in self.read(profiles)['entries'] if row['id'] == identity), None)
        if row is None:
            raise ValueError('保存的地址不存在')
        return row

    def delete(self, identity, profiles):
        data = self.read(profiles)
        row = self.find(identity, profiles)
        default = profiles[row['environment']]
        if (row['address'], row['activity_content_url']) == (default['address'], default['activity_content_url']):
            raise ValueError('请先选择其他默认地址，再删除当前默认地址')
        data['entries'].remove(row)
        self.write(self.path, data)
