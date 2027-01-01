import 'dart:io';
import 'dart:convert';
import 'package:yaml/yaml.dart';
import '../../../../FastCatAPP/lib/fcboard/security/fastcat_subscription_decoder.dart';

Future<void> main() async {
  final test = jsonDecode(await stdin.transform(utf8.decoder).join());
  final config = FastCatSubscriptionDecoder.decodeWithKeys(
    test['envelope'], keys: {'lab': test['key']},
  );
  final doc = loadYaml(config);
  if (test['protocols'] == true) {
    if (config.contains('never-share-this') || config.contains('node-credential-')) {
      throw StateError('server data in subscription');
    }
    final types = <String,String>{};
    for (final p in doc['proxies']) {
      types[p['name']] = p['type'];
      if (p['type'] == 'hysteria2' && p['obfs-password'] != 'client-transport-value') {
        throw StateError('transport credential missing');
      }
    }
    stdout.writeln(jsonEncode(types));
    return;
  }
  final names = <String>[];
  for (final p in doc['proxies']) {
    if (p['uuid'] != test['uuid']) throw StateError('mismatched owner');
    names.add(p['name']);
  }
  stdout.writeln(jsonEncode({
    'names': names,
    'fallback': doc['proxy-groups'].any((p) =>
        p['name'] == 'Example' && p['type'] == 'fallback' && p['proxies'].length == 2),
  }));
}
