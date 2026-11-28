# Formal 1.2 selected UI payload update

This opt-in profile reproduces the eight UI modules shipped in the reviewed
2026-10-25 formal 1.2 composition (`6602600d…`). It is separate from the generic
`patch-python23-feature-ui.py` source composer: that composer contains additional
branches which were not selected for this package. Do not replace the generic
composer's source selection with this historical release profile.

The required inputs are the eight **reviewed mixed-local parent PYCs** named by
`formal12-selected-delta.json`, or their exact final identities. Generic retail
PYCs and unknown later edits fail closed. The profile stores only 33 unique ASCII
source edit blocks; it contains no retail bytecode, account data, binaries, or
new appearance/activity/runtime-admission append. F6 and the withdrawn later room
chat investigation are excluded.

From the repository root, make an independent eight-module output:

```powershell
python scripts/patch-python23-formal12-ui.py C:/owned-reviewed-parent/res/uiRes --output C:/owned-candidate/res/uiRes
python scripts/patch-python23-formal12-ui.py C:/owned-candidate/res/uiRes --check
python scripts/test-formal12-selected-ui.py
python scripts/test-room-preview-ui.py
```

Use a new owned output directory, not the installed game directory. Only these
eight named PYC files are read; the input files are never overwritten. All inputs
are checked before the output directory is created. The output is regular copies,
not hard links. Already-final inputs are validated and retained byte for byte.

Every replacement checks the full parent PYC and payload SHA/size, unique source
context at each step, the exact final PYC/payload identity and reverse restoration
of the original bytes. Only one serialized ASCII source constant changes; the
header, original retail code objects and other constants remain unchanged.

The shipped sender/draft guard, owner/pet, spectator layout, ACK2 and lobby-filter
sources already exist in the release baseline. This integration does not roll
back generic source branches to match the old release. The two lobby-preview
functions are explicitly aligned with the shipped difficulty retirement; the
receiver and original room-card geometry remain intact. The migrated preview
test retains the metadata rejection and geometry checks and replaces the obsolete
level-display/query expectations with no-query/no-difficulty-display assertions.

The profile is source/build evidence, not an approval to install. Byte equality
lets the previous exact-eight Py2.3 and combined UI test receipts apply to this
reconstruction. It does not establish real-player UI or native behavior.
