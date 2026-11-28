# Appended to both chat screens. Word moderation belongs to the live server
# dictionary. Baking terms into the client would keep masking deleted GM terms
# and would require a new client release after every dictionary edit.
# Preserve the native formatter (markup/emoji controls), without a local list.
def filterChatMsg(msg, qqtPreviousFilter=filterChatMsg):
    return qqtPreviousFilter(msg)
