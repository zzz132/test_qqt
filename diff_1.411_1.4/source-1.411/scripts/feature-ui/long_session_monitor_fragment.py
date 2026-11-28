# coding: ascii
# QQT_LONG_SESSION_MONITOR_V1 -- optional, append after reviewed uiMain.
# These are Python OnDraw COMPLETION intervals, never GPU Present/FPS.
# Installation does not create a widget, drain a queue, or change game state.
# TSV: all columns are integers; -1 is missing. Header is documented below.


class _QQTLongSessionMonitorV1:
    columns = ('seq', 'elapsed_ms', 'callback_count', 'interval_count',
        'interval_sum_us', 'interval_max_us', 'interval_mean_us',
        'h_le8ms', 'h_le16ms', 'h_le33ms', 'h_le50ms', 'h_le100ms',
        'h_le250ms', 'h_le1000ms', 'h_gt1000ms', 'draw_errors',
        'observer_errors', 'phase', 'phase_changes', 'game_entries',
        'game_exits', 'state', 'state_changes', 'round_changes',
        'event_rows_len', 'event_stage_rows_len', 'team_pending_len',
        'friend_pending_len', 'gc_status', 'gc_objects', 'gc_samples',
        'gc_cost_us', 'gc_total_cost_us', 'sample_cost_us',
        'sample_max_cost_us', 'write_cost_us', 'write_max_cost_us',
        'clock_kind', 'stop_reason', 'hook_kind')
    bounds = (8000, 16000, 33000, 50000, 100000, 250000, 1000000)
    file_cap = 2097152
    total_cap = 4194304
    reserve = 1024
    row_cap = 17280
    callback_cap = 10000000
    duration_cap = 86400
    gc_cap = 120

    def __init__(self, namespace, os_module, time_module, directory, token,
                 hook_kind):
        self.namespace, self.os, self.time = namespace, os_module, time_module
        self.directory, self.token, self.hook_kind = directory, token, hook_kind
        self.pid = int(self.os.getpid())
        self.start_unix_ms = int(self.time.time() * 1000)
        self.clock = getattr(self.time, 'perf_counter', None)
        self.clock_kind = 1
        if self.clock is None:
            self.clock = getattr(self.time, 'clock', None)
            self.clock_kind = 2
        if self.clock is None:
            self.clock, self.clock_kind = self.time.time, 3
        self.started = self.clock()
        self.previous = None
        self.next_sample = self.started
        self.next_flush = self.started + 5.0
        self.next_gc = self.started + 60.0
        try:
            self.integer = long
        except NameError:
            self.integer = int
        self.callbacks, self.intervals, self.sum_us, self.max_us = 0, 0, self.integer(0), -1
        self.hist = [0, 0, 0, 0, 0, 0, 0, 0]
        self.draw_errors, self.observer_errors, self.sequence = 0, 0, 0
        self.phase, self.phase_changes, self.game_entries = -1, 0, 0
        self.game_exits, self.state, self.state_changes = 0, -1, 0
        self.round_changes, self.round_token = 0, None
        self.lengths = (-1, -1, -1, -1)
        self.gc_status, self.gc_objects, self.gc_samples = 0, -1, 0
        self.gc_cost_us, self.gc_total_cost_us = -1, 0
        self.sample_cost_us, self.sample_max_cost_us = -1, -1
        self.write_cost_us, self.write_max_cost_us = -1, -1
        self.gc_module = None
        if self.os.environ.get('QQT_LONG_SESSION_GC') == '1':
            try:
                import gc as private_gc
                if callable(getattr(private_gc, 'get_objects', None)):
                    self.gc_module = private_gc
                    self.gc_status = 4
                else:
                    self.gc_status = 2
            except:
                self.gc_status = 2
        self.base = u'ui-%d-%d' % (self.pid, self.start_unix_ms)
        self.segment, self.owned = 1, 0
        self.enabled, self.stop_reason, self.pending_reason = 1, 0, 0
        self.lock_path = self.os.path.join(self.directory, u'ui-write.lock')
        self.stop_path = self.os.path.join(self.os.path.dirname(self.directory),
                                          u'stop.flag')

    def _length(self, value):
        if type(value) in (list, tuple, dict):
            return len(value)
        return -1

    def _ascii(self, value):
        if type(value) == type(u''):
            # Builtin codecs work without an encodings/ search path.
            import _codecs as private_codecs
            return private_codecs.ascii_encode(value)[0]
        return value

    def _sample(self, now):
        before = self.clock()
        ns = self.namespace
        phase = -1
        getter = ns.get('Win_GetCurScreen')
        if callable(getter):
            try:
                name = getter()
                if type(name) in (str, type(u'')):
                    if type(name) == type(u'') and type(u'') != type(''):
                        name = self._ascii(name)
                    phase = 0
                    for candidate, number in (('logo', 1), ('login', 2),
                        ('selSect', 3), ('selRoom', 4), ('room', 5),
                        ('game', 6), ('shop', 7)):
                        if name == candidate:
                            phase = number
                            break
            except:
                self.observer_errors += 1
        if phase >= 0 and self.phase >= 0 and phase != self.phase:
            self.phase_changes += 1
        entry = phase == 6 and self.phase != 6
        if entry:
            self.game_entries += 1
            self.round_changes += 1
        if self.phase == 6 and phase >= 0 and phase != 6:
            self.game_exits += 1
        self.phase = phase
        state = -1
        if 'qqtEventRun' in ns:
            state = 0
            if ns.get('qqtEventPreparing') is not None:
                state = 1
            run = ns.get('qqtEventRun')
            if type(run) in (str, type(u'')) and len(run) > 0:
                state = 2
            if ns.get('qqtEventFinish') is not None:
                state = 3
            if ns.get('qqtEventReplay') == 1:
                state = 4
        if state >= 0 and self.state >= 0 and state != self.state:
            self.state_changes += 1
        self.state = state
        # Only the existing event-run and practice-stage observations are
        # known here. No claim to count every native round/stage is made.
        token = None
        if phase == 6:
            run = ns.get('qqtEventRun')
            if type(run) in (str, type(u'')) and 0 < len(run) <= 64:
                token = (1, run)
            else:
                stage = ns.get('qqtPracticeStage')
                if ns.get('qqtPracticeCategory') and type(stage) == int:
                    if 0 <= stage <= 256:
                        token = (2, stage)
        if (not entry and token is not None and self.round_token is not None
            and token != self.round_token):
            self.round_changes += 1
        self.round_token = token
        stage = ns.get('qqtEventStage')
        stage_rows = None
        if type(stage) == dict:
            stage_rows = stage.get('rows')
        friend = ns.get('qqtTrackState')
        friend_pending = None
        if type(friend) == dict:
            friend_pending = friend.get('pending')
        self.lengths = (self._length(ns.get('qqtEventRows')),
            self._length(stage_rows), self._length(ns.get('qqtTeamStepPending')),
            self._length(friend_pending))
        if self.gc_module is not None and now >= self.next_gc:
            self.next_gc = now + 60.0
            if self.gc_samples >= self.gc_cap:
                self.gc_status = 3
            else:
                self.gc_samples += 1
                gc_before = self.clock()
                try:
                    # Do not retain the temporary list, inspect its objects,
                    # collect, or change GC's enabled/threshold settings.
                    self.gc_objects = len(self.gc_module.get_objects())
                    self.gc_status = 1
                except:
                    self.gc_objects, self.gc_status = -1, 2
                    self.observer_errors += 1
                self.gc_cost_us = max(0, int((self.clock() - gc_before) * 1000000))
                self.gc_total_cost_us += self.gc_cost_us
        self.sample_cost_us = max(0, int((self.clock() - before) * 1000000))
        self.sample_max_cost_us = max(self.sample_max_cost_us, self.sample_cost_us)
        self.next_sample = now + 1.0

    def _row(self, now, reason):
        mean = -1
        if self.intervals:
            mean = self.sum_us // self.intervals
        numbers = (self.sequence + 1, max(0, int((now - self.started) * 1000)),
            self.callbacks, self.intervals, self.sum_us, self.max_us, mean)
        numbers += tuple(self.hist)
        numbers += (self.draw_errors, self.observer_errors, self.phase,
            self.phase_changes, self.game_entries, self.game_exits, self.state,
            self.state_changes, self.round_changes)
        numbers += self.lengths
        numbers += (self.gc_status, self.gc_objects, self.gc_samples,
            self.gc_cost_us, self.gc_total_cost_us, self.sample_cost_us,
            self.sample_max_cost_us, self.write_cost_us, self.write_max_cost_us,
            self.clock_kind, reason, self.hook_kind)
        return self._ascii('\t'.join([str(value) for value in numbers]) + '\n')

    def _filename(self, segment):
        suffix = u''
        if segment == 2:
            suffix = u'-2'
        return self.os.path.join(self.directory, self.base + suffix + u'.tsv')

    def _header(self):
        return self._ascii('#qqt-long-session-ui\t1\t%d\t%s\t%d\n%s\n' % (
            self.pid, self.token, self.start_unix_ms,
            '\t'.join(self.columns)))

    def _ui_key(self, name):
        if type(name) != type(u''):
            import _codecs as private_codecs
            try:
                name = private_codecs.ascii_decode(name)[0]
            except UnicodeError:
                return None
        if not name.startswith(u'ui-') or not name.endswith(u'.tsv'):
            return None
        parts = name[:-4].split(u'-')
        if len(parts) not in (3, 4):
            return None
        if len(parts) == 4 and parts[3] != u'2':
            return None
        if not (1 <= len(parts[1]) <= 10 and parts[1].isdigit() and
                1 <= len(parts[2]) <= 16 and parts[2].isdigit()):
            return None
        return parts[1] + u'-' + parts[2]

    def _budget_notice(self):
        try:
            flags = self.os.O_WRONLY | self.os.O_CREAT | self.os.O_EXCL
            flags |= getattr(self.os, 'O_BINARY', 0)
            fd = self.os.open(self.stop_path, flags, 384)
            try:
                self.os.write(fd, self._ascii('ui-budget-limit\n'))
            finally:
                self.os.close(fd)
        except:
            # Never overwrite a user's stop request, retry, or mask OnDraw.
            pass

    def _flush_locked(self, now, reason):
        count, total, keys = 0, 0, {}
        current = self._filename(self.segment)
        current_size = 0
        current_exists = 0
        for name in self.os.listdir(self.directory):
            key = self._ui_key(name)
            if key is None:
                continue
            count += 1
            if count > 32:
                self._budget_notice()
                self.enabled, self.stop_reason = 0, 1
                return
            keys[key] = 1
            path = self.os.path.join(self.directory, name)
            # The launcher supplies a private directory without reparse
            # entries. Never follow a symbolic-link UI file if present.
            if self.os.path.islink(path) or not self.os.path.isfile(path):
                raise IOError('non-regular UI monitor file')
            size = self.os.path.getsize(path)
            if size > self.file_cap:
                self._budget_notice()
                self.enabled, self.stop_reason = 0, 1
                return
            total += size
            if path == current:
                current_size, current_exists = size, 1
        if len(keys) > 16 or (self.base[3:] not in keys and len(keys) >= 16):
            self._budget_notice()
            self.enabled, self.stop_reason = 0, 1
            return
        if not self.owned and current_exists:
            raise IOError('UI monitor filename collision')
        header = self._ascii('')
        if not current_exists:
            header = self._header()
        row = self._row(now, reason)
        if (not reason and self.segment == 1 and
                current_size + len(header) + len(row) > self.file_cap - self.reserve):
            self.segment, self.owned = 2, 0
            current = self._filename(2)
            if self.os.path.exists(current):
                raise IOError('UI monitor second segment collision')
            current_size, current_exists, header = 0, 0, self._header()
        if (not reason and (current_size + len(header) + len(row) >
                self.file_cap - self.reserve or total + len(header) + len(row) >
                self.total_cap - self.reserve)):
            reason, row = 1, self._row(now, 1)
        payload = header + row
        if (count + int(not current_exists) > 32 or
            current_size + len(payload) > self.file_cap or
            total + len(payload) > self.total_cap):
            self._budget_notice()
            self.enabled, self.stop_reason = 0, 1
            return
        flags = self.os.O_WRONLY | getattr(self.os, 'O_BINARY', 0)
        if current_exists:
            flags |= self.os.O_APPEND
        else:
            flags |= self.os.O_CREAT | self.os.O_EXCL
        fd = self.os.open(current, flags, 384)
        try:
            if self.os.write(fd, payload) != len(payload):
                raise IOError('short UI monitor write')
        finally:
            self.os.close(fd)
        self.sequence += 1
        self.owned = 1
        if reason:
            self.stop_reason, self.enabled = reason, 0
            if reason == 1:
                self._budget_notice()

    def _flush(self, now, reason):
        before = self.clock()
        acquired = 0
        try:
            try:
                if self.os.path.exists(self.stop_path):
                    reason = 5
                try:
                    self.os.mkdir(self.lock_path)
                    acquired = 1
                except OSError:
                    import sys as private_sys
                    error = private_sys.exc_info()[1]
                    if (getattr(error, 'errno', None) == 17 and
                            self.os.path.isdir(self.lock_path)):
                        if reason == 5:
                            self.enabled, self.stop_reason = 0, 5
                        return
                    raise
                if self.os.path.exists(self.stop_path):
                    reason = 5
                self._flush_locked(now, reason)
            except:
                self.observer_errors += 1
                self.enabled = 0
        finally:
            if acquired:
                try:
                    self.os.rmdir(self.lock_path)
                except:
                    self.observer_errors += 1
                    self.enabled = 0
            self.write_cost_us = max(0, int((self.clock() - before) * 1000000))
            self.write_max_cost_us = max(self.write_max_cost_us, self.write_cost_us)

    def observe(self, failed):
        if not self.enabled:
            return
        now = self.clock()
        if self.pending_reason:
            if now >= self.next_flush:
                self.next_flush = now + 5.0
                self._flush(now, self.pending_reason)
            return
        self.callbacks += 1
        self.draw_errors += int(bool(failed))
        if self.previous is not None:
            if now < self.previous:
                self.observer_errors += 1
                # A wall-clock fallback may move backwards. Rebase only
                # deadlines, never report a negative/zero fake interval.
                self.next_sample, self.next_flush = now, now + 5.0
                self.next_gc = now + 60.0
            else:
                interval = int((now - self.previous) * 1000000)
                self.intervals += 1
                self.sum_us += interval
                self.max_us = max(self.max_us, interval)
                index = 0
                while index < 7 and interval > self.bounds[index]:
                    index += 1
                self.hist[index] += 1
        self.previous = now
        if now >= self.next_sample:
            self._sample(now)
        reason = 0
        if self.callbacks >= self.callback_cap:
            reason = 3
        elif now - self.started >= self.duration_cap:
            reason = 4
        elif self.sequence + 1 >= self.row_cap:
            reason = 2
        if reason:
            self.pending_reason = reason
        if now >= self.next_flush:
            self.next_flush = now + 5.0
            self._flush(now, reason)


def _qqtLongSessionPrivateOSV1():
    try:
        import os as private_os
        return private_os
    except ImportError:
        # The retail DLL's no-site interpreter may have no os.py/ntpath.py.
        # nt is a Windows BUILTIN, not a dependency on the game's globals.
        import nt as private_nt
        class PrivatePath:
            def __init__(self, native):
                self.native = native
            def isabs(self, path):
                return (len(path) >= 3 and path[1] == u':' and
                        path[2] in (u'/', u'\\') and path[0].isalpha())
            def abspath(self, path):
                if not self.isabs(path):
                    raise ValueError('monitor path must be drive-absolute')
                parts = path.replace(u'/', u'\\').split(u'\\')
                if u'..' in parts:
                    raise ValueError('monitor parent traversal')
                return u'\\'.join([part for part in parts if part != u'.'])
            def join(self, parent, leaf):
                return parent.rstrip(u'\\/') + u'\\' + leaf
            def dirname(self, path):
                path = path.replace(u'/', u'\\').rstrip(u'\\')
                return path[:path.rfind(u'\\')]
            def exists(self, path):
                try:
                    self.native.stat(path)
                    return 1
                except OSError:
                    return 0
            def isdir(self, path):
                try:
                    return self.native.stat(path)[0] & 61440 == 16384
                except OSError:
                    return 0
            def isfile(self, path):
                try:
                    return self.native.stat(path)[0] & 61440 == 32768
                except OSError:
                    return 0
            def islink(self, path):
                stat = getattr(self.native, 'lstat', self.native.stat)
                return stat(path)[0] & 61440 == 40960
            def getsize(self, path):
                return self.native.stat(path)[6]
        class PrivateOS:
            pass
        private_os = PrivateOS()
        for name in ('environ', 'getpid', 'mkdir', 'rmdir', 'listdir',
                     'open', 'write', 'close', 'O_WRONLY', 'O_APPEND',
                     'O_CREAT', 'O_EXCL', 'O_BINARY'):
            setattr(private_os, name, getattr(private_nt, name))
        private_os.path = PrivatePath(private_nt)
        return private_os


def _qqtInstallLongSessionMonitorV1(namespace):
    if namespace.get('qqtLongSessionMonitorState') is not None:
        return
    try:
        private_os = _qqtLongSessionPrivateOSV1()
        if private_os.environ.get('QQT_LONG_SESSION_MONITOR') != '1':
            return
        import time as private_time
        directory = private_os.environ.get('QQT_LONG_SESSION_DIR', '')
        token = private_os.environ.get('QQT_LONG_SESSION_TOKEN', '')
        if type(directory) != type(u''):
            # nt.environ in Python 2.3 contains filesystem/ACP byte strings.
            # Use Windows' builtin codec even when encodings/ is not shipped.
            try:
                directory = directory.decode('mbcs')
            except LookupError:
                import _codecs as private_codecs
                directory = private_codecs.mbcs_decode(directory)[0]
        if (not directory or not private_os.path.isabs(directory) or
                len(token) != 32):
            return
        for character in token:
            if character not in '0123456789abcdef':
                return
        # Directory creation/ownership and Windows reparse checks belong to
        # the launcher. Do not fall back to CWD/the protected game tree.
        if directory.startswith(u'\\\\') or directory.startswith(u'//'):
            return
        if u'..' in directory.replace(u'\\', u'/').split(u'/'):
            return
        for character in directory:
            if ord(character) < 32 or ord(character) == 127:
                return
        directory = private_os.path.abspath(directory)
        components = directory.replace(u'\\', u'/').lower().split(u'/')
        if u'client-patched' in components or not private_os.path.isdir(directory):
            return
        target, original, kind = None, None, 0
        for name, number in (('UI', 1), ('QQTPracticeWatcher', 2),
                             ('QQTSpectatorPump', 3)):
            candidate = namespace.get(name)
            callback = getattr(candidate, 'OnDraw', None)
            if getattr(callback, 'im_self', None) is None:
                callback = getattr(callback, 'im_func', callback)
            if callable(callback):
                existing = getattr(callback, '_qqt_long_session_monitor_v1', None)
                if existing is not None:
                    namespace['qqtLongSessionMonitorState'] = existing
                    return
                target, original, kind = candidate, callback, number
                break
        if original is None:
            return
        monitor = _QQTLongSessionMonitorV1(namespace, private_os, private_time,
                                         directory, token, kind)
        def observed(*args, **keywords):
            failed = 1
            try:
                result = original(*args, **keywords)
                failed = 0
                return result
            finally:
                try:
                    monitor.observe(failed)
                except:
                    monitor.observer_errors += 1
                    monitor.enabled = 0
        # Retail widgets are classic classes, with zero-argument callback
        # functions. Assign a function, not a descriptor/new widget instance.
        observed._qqt_long_session_monitor_v1 = monitor
        target.OnDraw = observed
        namespace['qqtLongSessionMonitorState'] = monitor
    except:
        # Optional instrumentation must never prevent uiMain from loading.
        return


_qqtInstallLongSessionMonitorV1(globals())
