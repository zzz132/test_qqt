# Trusted framework code: downloaded files are only constrained TSV data.
def qqtLoadActivityItemRegistry():
    try:
        source = open('config/activity-content/items.tsv', 'rb')
    except IOError:
        return
    data = source.read(3145729)
    source.close()
    if len(data) > 3145728:
        raise ValueError('activity item registry too large')
    import itemCFG
    pending = {}
    for line in data.split('\n'):
        if not line:
            continue
        fields = line.split('\t')
        if len(fields) != 5:
            raise ValueError('invalid activity item row')
        item = int(fields[0])
        if item < 33000 or item > 33999 or str(item) != fields[0] or fields[2] != fields[0] or item in pending:
            raise ValueError('invalid activity item identity')
        category = fields[1]
        if category not in ('platform','bg','bomb','cap','fhadorn','bhadorn','thadorn','hair','mask','eye','mouth','ear','cloth','cladorn','fpack','npack','leg','foot','huanying','footprint','frame','enter','namecard','namecardbound','petcard'):
            raise ValueError('unsupported activity item category')
        text = []
        for column, limit in ((fields[3], 64), (fields[4], 1024)):
            if not column or len(column) % 2 or len(column) > limit * 2:
                raise ValueError('invalid activity text length')
            for character in column:
                if character not in '0123456789abcdef':
                    raise ValueError('invalid activity text encoding')
            decoded = ''.join([chr(int(column[index:index+2], 16)) for index in range(0, len(column), 2)])
            if '\x00' in decoded or '\r' in decoded or '\n' in decoded or '\t' in decoded:
                raise ValueError('invalid activity text')
            text.append(decoded)
        row = (category, item, text[0], text[1], '', 0)
        if itemCFG.itemList.has_key(item) and itemCFG.itemList[item] != row:
            raise ValueError('activity item ID collision')
        pending[item] = row
    itemCFG.itemList.update(pending)

qqtLoadActivityItemRegistry()
