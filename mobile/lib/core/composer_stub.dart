import 'package:material_ui/material_ui.dart';

/// Composer contract stub for Wave 3 (todos 8, 9, 10).
/// Replaced by `features/composer` in todo 10.
class Composer extends StatelessWidget {
  const Composer({
    super.key,
    required this.space,
    this.thread,
    required this.onSent,
  });

  final String space;
  final String? thread;
  final void Function(String threadId) onSent;

  @override
  Widget build(BuildContext context) {
    return const SizedBox.shrink();
  }
}
