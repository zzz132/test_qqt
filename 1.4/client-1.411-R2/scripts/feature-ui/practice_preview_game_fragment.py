# coding: ascii
# Delayed-bubble preview moved to the native world render pass.
#
# The previous version registered 64 TStatic markers in the GAME screen. Those
# are HUD widgets: they are drawn after the native scene, so the marker texture
# covered the player instead of being occluded like a native bubble. A runtime
# SCREEN.OnDraw is not an option either: the native callback mask is fixed when
# the game window is built, and a top-level overlay stays below the native game
# surface (34 observed OnDraw calls, no pixel).
#
# native/qqt-features-adapted/practice_pending_visual.h now constructs one
# standalone retail bubble visual and draws it once per outer frame before the
# first world character draw. Nothing is registered here; practice_journal_
# fragment.py hides any legacy UI.game.qqtPendingBubbleN widgets left by an
# older payload.
qqtPendingBubblePreviewNative = 1
