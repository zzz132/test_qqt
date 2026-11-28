# Use the supplied short card at its original eighteen-pixel height.
# No player name is moved or resized.
# Both top and bottom seat archetypes create the other six room seats.
for qqtCardSeat in ('player1', 'player5'):
    qqtCardControl = getattr(UI_children_room.children, qqtCardSeat).children.namecard
    qqtCardX, qqtCardY, qqtCardW, qqtCardH = qqtCardControl.rect
    qqtCardControl.rect = (qqtCardX, qqtCardY, qqtCardW, 18)
