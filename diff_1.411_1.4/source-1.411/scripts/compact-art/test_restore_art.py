"""Offline adversarial fixtures for the installer art restorer."""
import concurrent.futures
import hashlib
import lzma
from pathlib import Path
import struct
import tempfile
import unittest
import zlib
import restore_art as r

class RestoreTests(unittest.TestCase):
 def setUp(self):
  self.tmp=tempfile.TemporaryDirectory();self.root=Path(self.tmp.name);self.out=self.root/'pixels'
  self.raw=b'\x01\x02\x03\xff'*4
  self.digest=hashlib.sha256(r.PLANE.pack(b'QTHDPIX1',2,2)+self.raw).digest()
  self.row=(b'a'*32,1,1,2,2,self.digest)
 def tearDown(self):self.tmp.cleanup()
 def media(self,raw):
  p=self.root/'media';p.write_bytes(lzma.compress(raw));return p
 def block(self,idx=0,pixels=None):
  pixels=self.raw if pixels is None else pixels
  return struct.pack('<4sBI',b'QTP2',0,1)+struct.pack('<II',idx,len(pixels))+pixels
 def test_full_catalog_85005_and_limit(self):
  p=self.root/'index'
  for count in (85005,131072):
   p.write_bytes(struct.pack('<8sI',b'QQTHDIM1',count)+b''.join(r.ROW.pack(i.to_bytes(32,'little'),1,1,2,2,self.digest) for i in range(count)))
   self.assertEqual(len(r.catalog(p)),count)
  p.write_bytes(struct.pack('<8sI',b'QQTHDIM1',131073))
  with self.assertRaises(ValueError):r.catalog(p)
 def test_duplicate_and_truncated_catalog(self):
  p=self.root/'index';entry=r.ROW.pack(*self.row)
  for data in (b'x',struct.pack('<8sI',b'QQTHDIM1',2)+entry*2,struct.pack('<8sI',b'QQTHDIM1',1)+entry[:-1]):
   p.write_bytes(data)
   with self.assertRaises(ValueError):r.catalog(p)
 def test_uint32_index_85004(self):
  self.assertEqual(r.unpack_media(self.media(self.block(85004)),[self.row]*85005,self.out),{self.digest})
 def test_invalid_media_never_writes_bad_plane(self):
  cases=[self.block(1),self.block()[:-1],self.block(pixels=b'x'*16),struct.pack('<4sBI',b'QTP2',0,1)+b'x']
  for data in cases:
   with self.assertRaises(ValueError):r.unpack_media(self.media(data),[self.row],self.out)
   self.assertFalse(self.out.exists())
 def test_duplicate_media_rejected(self):
  data=struct.pack('<4sBI',b'QTP2',0,2)+(struct.pack('<II',0,len(self.raw))+self.raw)*2
  with self.assertRaises(ValueError):r.unpack_media(self.media(data),[self.row]*2,self.out)
  self.assertEqual((self.out/(self.digest.hex()+'.bin')).read_bytes(),r.PLANE.pack(b'QTHDPIX1',2,2)+self.raw)
 def test_paths_escape(self):
  for name in ('../x','/x','C:/x','a\\x','a/../../x'):
   with self.assertRaises(ValueError):r.subfile(self.root,name)
 def test_archive_range_truncation_and_sha(self):
  data=b'fixture';packed=zlib.compress(data);sha=hashlib.sha256(data).hexdigest()
  self.assertEqual(r.decompress_source(packed,0,len(packed),len(data),sha),data)
  for args in ((-1,len(packed),len(data),sha),(0,len(packed)+1,len(data),sha),(0,len(packed)-1,len(data),sha),(0,len(packed),len(data),'0'*64),(0,len(packed),r.MAX_BLOCK_BYTES+1,sha)):
   with self.assertRaises(ValueError):r.decompress_source(packed,*args)
 def test_loose_extra_alias(self):
  runtime=self.root/'runtime';extra=self.root/'extra';extra.mkdir();(runtime/'data').mkdir(parents=True)
  (runtime/'data/object.idx').write_bytes(struct.pack('<4I',100,0,16,0));(extra/'alias.img').write_bytes(b'native')
  src=r.NativeSources(runtime,extra,b'')
  self.assertEqual(src.read('loose','alias.img',hashlib.sha256(b'native').hexdigest(),{}),b'native')
  with self.assertRaises(ValueError):src.read('loose','alias.img','0'*64,{})
 def test_concurrent_same_physical_atomic(self):
  with concurrent.futures.ThreadPoolExecutor(8) as pool:list(pool.map(lambda _:r.checked_plane(self.out,self.row,self.raw),range(64)))
  self.assertEqual(list(self.out.iterdir()),[self.out/(self.digest.hex()+'.bin')])
  self.assertEqual(hashlib.sha256(next(self.out.iterdir()).read_bytes()).digest(),self.digest)

if __name__=='__main__':unittest.main(verbosity=2)
