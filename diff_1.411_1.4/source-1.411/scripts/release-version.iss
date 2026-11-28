#ifndef AppVersion
  #define VersionFile FileOpen(SourcePath + "../VERSION")
  #define AppVersion Trim(FileRead(VersionFile))
  #expr FileClose(VersionFile)
#endif
#ifndef AppDisplayVersion
  #define TrimVersionZero(str V) (Copy(V, Len(V) - 1, 2) == ".0" ? Copy(V, 1, Len(V) - 2) : V)
  #define AppDisplayVersion TrimVersionZero(TrimVersionZero(AppVersion))
#endif
