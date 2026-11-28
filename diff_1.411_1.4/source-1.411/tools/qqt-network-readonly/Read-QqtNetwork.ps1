param([int]$ClientPid=0)
$ErrorActionPreference='Stop'
if(-not [Environment]::Is64BitProcess){throw 'Run with 64-bit Windows PowerShell.'}
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
using System.Collections.Generic;
public class QqtModule {public string ModuleName,FileName;public int ModuleMemorySize;public IntPtr BaseAddress;}
public static class QqtReadOnlyIat {
 [DllImport("kernel32.dll",SetLastError=true)] static extern IntPtr OpenProcess(uint access,bool inherit,int pid);
 [DllImport("kernel32.dll",SetLastError=true)] static extern bool ReadProcessMemory(IntPtr h,IntPtr p,byte[] b,UIntPtr n,out UIntPtr got);
 [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr h);
 [StructLayout(LayoutKind.Sequential)] struct Info {public IntPtr Base;public uint Size;public IntPtr Entry;}
 [DllImport("psapi.dll",SetLastError=true)] static extern bool EnumProcessModulesEx(IntPtr h,[Out] IntPtr[] modules,uint size,out uint needed,uint flags);
 [DllImport("psapi.dll",CharSet=CharSet.Unicode)] static extern uint GetModuleFileNameEx(IntPtr h,IntPtr module,StringBuilder path,uint size);
 [DllImport("psapi.dll")] static extern bool GetModuleInformation(IntPtr h,IntPtr module,out Info info,uint size);
 public static QqtModule[] Modules(int pid) {
  IntPtr h=OpenProcess(0x410,false,pid);
  if(h==IntPtr.Zero)throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error());
  try {IntPtr[] modules=new IntPtr[1024];uint needed;
   if(!EnumProcessModulesEx(h,modules,(uint)(modules.Length*IntPtr.Size),out needed,3)||needed>modules.Length*IntPtr.Size)throw new Exception("Cannot enumerate bounded module list");
   var result=new List<QqtModule>();
   for(int i=0;i<needed/IntPtr.Size;i++){var path=new StringBuilder(32768);Info info;
    if(GetModuleFileNameEx(h,modules[i],path,32768)==0||!GetModuleInformation(h,modules[i],out info,(uint)Marshal.SizeOf(typeof(Info))))throw new Exception("Module list changed or unreadable");
    result.Add(new QqtModule{FileName=path.ToString(),ModuleName=System.IO.Path.GetFileName(path.ToString()),BaseAddress=info.Base,ModuleMemorySize=(int)info.Size});
   }return result.ToArray();
  }finally{CloseHandle(h);}
 }
 public static uint ReadSlot(int pid,long address) {
  IntPtr h=OpenProcess(0x410,false,pid); // QUERY_INFORMATION | VM_READ only
  if(h==IntPtr.Zero) throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error());
  try {byte[] b=new byte[4];UIntPtr got;
   if(!ReadProcessMemory(h,new IntPtr(address),b,new UIntPtr(4),out got)||got.ToUInt64()!=4) throw new System.ComponentModel.Win32Exception(Marshal.GetLastWin32Error());
   return BitConverter.ToUInt32(b,0);
  } finally {CloseHandle(h);}
 }
}
'@
$pins=@{
 'vqqsdl.dll'=@{sha='11e6eac29128f64a370560bede55d42dd44866f0a1ea56d437175ae569376c3e';slots=@{sendto=0x8524c;recvfrom=0x85284;select=0x8525c;closesocket=0x85250;send=0x85288;recv=0x8526c}}
 'tenqqt.dll'=@{sha='fe88059c3e5e1c6b6b3a2746acf9d9711a87a40241d6e272908229c0d83596db';slots=@{sendto=0xb5460;recvfrom=0xb5464;select=0xb5444;closesocket=0xb5438;send=0xb5434;recv=0xb543c}}
}
$wanted=@('client.exe','qqtfeatures.pyd','vqqsdl.dll','tenqqt.dll','qqtppp.dll')
$report=[ordered]@{tool='QQT ordinary network read-only snapshot v1';utc=[DateTime]::UtcNow.ToString('o');read_only=$true;memory_read_scope='Only 12 known Winsock IAT slots, 4 bytes each, per Client.exe';network_packets_sent=0;status='collected';clients=@();limitations=@('Module hashes are disk files at loaded module paths, not hashes of loaded memory images. Files can change after load.','Snapshots are not atomic. IAT owner qqtfeatures proves pointer ownership only, not active login/session or QUR transmission.','No packet, credential, adapter state, heap, command line or general memory is collected. No injection or process mutation.')}
$targets=if($ClientPid-gt0){@(Get-Process -Id $ClientPid)}else{@(Get-Process -Name Client -ErrorAction SilentlyContinue)}
if($targets.Count-gt8){throw 'More than 8 clients: select one explicit ClientPid.'}
foreach($p in $targets){
 $item=[ordered]@{pid=$p.Id;status='collected';modules=@();iat=@();udp_local_ports=@();tcp_local_ports=@();errors=@()}
 try {
  if($p.ProcessName-ne'Client' -or [IO.Path]::GetFileName($p.Path)-ine'Client.exe'){throw 'Only Client.exe is allowed'}
  $item.path=$p.Path;$item.started_utc=$p.StartTime.ToUniversalTime().ToString('o')
  $modules=@([QqtReadOnlyIat]::Modules($p.Id))
  foreach($m in $modules){
   $name=$m.ModuleName.ToLowerInvariant()
   if($name-notin$wanted){continue}
   $sha=$null
   try{if((Get-Item -LiteralPath $m.FileName).Length-gt268435456){throw 'Module exceeds hash size bound'};$stream=[IO.File]::OpenRead($m.FileName);$hasher=[Security.Cryptography.SHA256]::Create();try{$sha=[BitConverter]::ToString($hasher.ComputeHash($stream)).Replace('-','').ToLowerInvariant()}finally{$stream.Dispose();$hasher.Dispose()}}catch{$item.errors+=('Hash '+$name+': '+$_.Exception.Message)}
   $item.modules+=@{name=$name;loaded_path=$m.FileName;disk_sha256=$sha;image_size=$m.ModuleMemorySize}
   if(-not$pins.ContainsKey($name)){continue}
   $pin=$pins[$name]
   if($sha-ne$pin.sha){$item.iat+=@{module=$name;status='unsupported_disk_hash_no_memory_read'};continue}
   foreach($entry in $pin.slots.GetEnumerator()){
    $row=@{module=$name;function=$entry.Key;status='unreadable';points_to_qqtfeatures=$false}
    try{
     if($entry.Value+4-gt$m.ModuleMemorySize){throw 'Slot outside mapped module'}
     $pointer=[long][QqtReadOnlyIat]::ReadSlot($p.Id,($m.BaseAddress.ToInt64()+$entry.Value))
     $owners=@($modules|Where-Object{$pointer-ge$_.BaseAddress.ToInt64() -and $pointer-lt($_.BaseAddress.ToInt64()+$_.ModuleMemorySize)})
     if($owners.Count-eq1){$row.target_module=$owners[0].ModuleName.ToLowerInvariant();$row.points_to_qqtfeatures=($row.target_module-eq'qqtfeatures.pyd');$row.status='read'}else{$row.status='target_outside_known_module'}
    }catch{$row.error=$_.Exception.Message}
    $item.iat+=$row
   }
  }
  try{$item.udp_local_ports=@(Get-NetUDPEndpoint -OwningProcess $p.Id -ErrorAction SilentlyContinue|Select-Object -ExpandProperty LocalPort -Unique)}catch{$item.errors+=('UDP table: '+$_.Exception.Message)}
  try{$item.tcp_local_ports=@(Get-NetTCPConnection -OwningProcess $p.Id -ErrorAction SilentlyContinue|Select-Object LocalPort,State -Unique)}catch{$item.errors+=('TCP table: '+$_.Exception.Message)}
  $p.Refresh();if($p.HasExited){$item.status='process_exited_during_snapshot'}
 }catch{$item.status='unavailable';$item.errors+=$_.Exception.Message}
 $report.clients+=$item
}
if(-not$targets.Count){$report.status='no_client_running'}
$dest=Join-Path $PSScriptRoot ('qqt-network-'+[DateTime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ')+'-'+[Guid]::NewGuid().ToString('N').Substring(0,6)+'.json')
$bytes=[Text.UTF8Encoding]::new($false).GetBytes(($report|ConvertTo-Json -Depth 10))
$f=[IO.File]::Open($dest,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
try{$f.Write($bytes,0,$bytes.Length)}finally{$f.Dispose()}
Write-Output ('Saved: '+$dest)
