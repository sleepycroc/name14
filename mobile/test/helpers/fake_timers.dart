import 'dart:async';

/// Timers that run only when a test lets time pass.
class FakeTimers {
  Duration _now = Duration.zero;
  final List<_FakeTimer> _active = <_FakeTimer>[];

  Timer start(Duration delay, void Function() callback) {
    final timer = _FakeTimer(this, _now + delay, callback);
    _active.add(timer);
    return timer;
  }

  /// Time until each active timer runs.
  List<Duration> get remaining => [for (final t in _active) t._due - _now];

  void elapse(Duration time) {
    _now += time;
    for (final timer in [..._active.where((t) => t._due <= _now)]) {
      if (_active.remove(timer)) timer._callback();
    }
  }
}

class _FakeTimer implements Timer {
  _FakeTimer(this._timers, this._due, this._callback);

  final FakeTimers _timers;
  final Duration _due;
  final void Function() _callback;

  @override
  bool get isActive => _timers._active.contains(this);

  @override
  int get tick => isActive ? 0 : 1;

  @override
  void cancel() => _timers._active.remove(this);
}
