<?php

declare(strict_types=1);

namespace CloudDesk;

final class Configs
{
    public function __construct(private Security $security)
    {
    }
    public static function defaults(): array
    {
        return json_decode(file_get_contents(__DIR__.'/client-defaults.json'), true, 32, JSON_THROW_ON_ERROR);
    }
    public static function canonical(array|object $content, array $orders = [], bool $preserveOrder = false): string
    {
        $sort = function (mixed $value, array $path = []) use (&$sort, $orders, $preserveOrder): mixed {
            if (!is_array($value) && !is_object($value)) {
                return $value;
            }
            if (is_array($value) && array_is_list($value)) {
                foreach ($value as $index => &$item) {
                    $item = $sort($item, [...$path, (string)$index]);
                }
                return $value;
            }
            $values = (array)$value;
            if (!$preserveOrder) {
                ksort($values);
            }
            $encoded = json_encode($path, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
            $preferred = $orders[$encoded] ?? [];
            $keys = array_unique(array_merge($preferred, array_keys($values)));
            $result = new \stdClass();
            foreach ($keys as $key) {
                if (array_key_exists($key, $values)) {
                    $result->{(string)$key} = $sort($values[$key], [...$path, (string)$key]);
                }
            }
            return $result;
        };
        return json_encode($sort($content), JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR);
    }
    public static function materialize(mixed $value, array $schema): mixed
    {
        if (($schema['type'] ?? null) === 'object' && is_array($value)) {
            if ($value === []) {
                return new \stdClass();
            }
            foreach ($value as $key => &$child) {
                $child = self::materialize($child, $schema['properties'][$key] ?? []);
            }
            unset($child);
        } elseif (($schema['type'] ?? null) === 'array' && is_array($value)) {
            foreach ($value as &$child) {
                $child = self::materialize($child, $schema['items'] ?? []);
            }
        }
        return $value;
    }
    public static function validateSigningKey(string $private, string $public): string
    {
        if (!function_exists('sodium_crypto_sign_seed_keypair')) throw new \RuntimeException('Ed25519 签名需要 PHP sodium 扩展');
        $secret = base64_decode(trim($private), true);
        $expected = base64_decode(trim($public), true);
        if ($secret === false || strlen($secret) !== 64) throw new \RuntimeException('签名私钥须为 Base64 编码的 64 字节 Ed25519 私钥，请填写解密后的内容');
        if ($expected === false || strlen($expected) !== 32) throw new \RuntimeException('签名公钥须为 Base64 编码的 32 字节 Ed25519 公钥');
        $pair = sodium_crypto_sign_seed_keypair(substr($secret,0,32));
        if (!hash_equals(sodium_crypto_sign_secretkey($pair),$secret)) throw new \RuntimeException('签名私钥内容无效');
        $derived = sodium_crypto_sign_publickey($pair);
        if (!hash_equals($expected,$derived)) throw new \RuntimeException('私钥与所填公钥不匹配，请核对原面板密钥');
        return base64_encode($derived);
    }

    public function encode(array $version, array $settings): string
    {
        $plain = self::canonical(self::materialize($version['content'], $version['schema'] ?? []), $version['field_order'] ?? [], true);
        $mode = $version['mode'];
        if ($mode === 'plain') {
            return $plain;
        }
        $key = $this->security->decrypt($settings['xor_key'] ?? null);
        if ($key === '') {
            throw new \RuntimeException('请先设置 XOR 密钥');
        }
        $cipher = '';
        for ($i = 0,$length = strlen($plain);$i < $length;$i++) {
            $cipher .= $plain[$i] ^ $key[$i % strlen($key)];
        }
        $payload = base64_encode($cipher);
        if ($mode === 'xor_base64') {
            return $payload;
        }
        if ($mode !== 'signed_xor_v2') {
            throw new \RuntimeException('加密模式无效');
        }
        if (!function_exists('sodium_crypto_sign_detached')) {
            throw new \RuntimeException('签名模式需要 PHP sodium 扩展');
        }
        $secret = base64_decode($this->security->decrypt($settings['signing_secret'] ?? null), true);
        if (!$secret || strlen($secret) !== 64) {
            throw new \RuntimeException('请先生成签名密钥');
        }
        return json_encode(['_format' => 'fastcat-config-v2','algorithm' => 'Ed25519','encoding' => 'xor+base64','payload' => $payload,'signature' => base64_encode(sodium_crypto_sign_detached($payload, $secret))], JSON_UNESCAPED_SLASHES | JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR);
    }
    public static function preflight(array $version): void
    {
        Plans::checkSchema($version['schema']);
        Plans::validate($version['content'], $version['schema']);
        Checks::order($version['field_order'] ?? []);
        if (($version['legacy_validation'] ?? false) || ($version['oss_validation'] ?? false)) {
            self::validate($version['content']);
            $walk = function (mixed $value, string $path = '$') use (&$walk): void {
                if (is_array($value) && ($value['enabled'] ?? null) === false) return;
                if (is_array($value)) { foreach ($value as $key => $child) $walk($child,$path.'.'.$key); }
                elseif (is_string($value) && (preg_match('/(?:^|[.\/])example\.(?:com|org|net)(?:[\/:]|$)/i',$value) || preg_match('/填写|替换为|你的下载域名/',$value))) throw new \RuntimeException('发布前请替换示例或占位参数：'.$path);
            };
            $walk($version['content']);
            foreach ($version['content']['update']['platforms'] ?? [] as $platform => $row) {
                if (!($row['enabled'] ?? false)) continue;
                if (!is_string($row['latest_version'] ?? null) || !preg_match('/^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$/',$row['latest_version'])) throw new \RuntimeException($platform.' 版本号格式无效');
                if (!in_array($row['source'] ?? 'direct',['direct','app_store'],true)) throw new \RuntimeException($platform.' 更新来源无效');
                if (isset($row['build']) && (!is_int($row['build']) || $row['build'] < 0)) throw new \RuntimeException($platform.' 构建号必须为非负整数');
                if (($row['source'] ?? 'direct') === 'app_store' && !preg_match('/^[0-9]+$/',(string)($row['app_id'] ?? ''))) throw new \RuntimeException($platform.' App Store ID 必须为数字');
                foreach ($row['artifacts'] ?? [] as $artifact) {
                    if (!preg_match('/^[a-f0-9]{64}$/i',$artifact['sha256'] ?? '')) throw new \RuntimeException($platform.' 安装包 SHA256 无效');
                    if (!is_int($artifact['size'] ?? null) || $artifact['size'] < 0) throw new \RuntimeException($platform.' 安装包大小必须为非负整数字节');
                }
            }
        }
    }
    public static function validate(array $content): void
    {
        foreach (array_merge($content['domains'] ?? [], $content['gateway_urls'] ?? [], $content['contact']['website'] ?? []) as $url) {
            if (!filter_var($url, FILTER_VALIDATE_URL) || !in_array(parse_url($url, PHP_URL_SCHEME), ['http','https'], true)) {
                throw new \RuntimeException('配置中的网络地址必须是 HTTP 或 HTTPS 地址');
            }
        }
        foreach ($content['update']['platforms'] ?? [] as $platform => $row) {
            if ($row['enabled'] ?? false) {
                if (empty($row['latest_version'])) {
                    throw new \RuntimeException($platform.' 缺少最新版本号');
                }
                if (($row['source'] ?? 'direct') === 'app_store' && empty($row['app_id'])) {
                    throw new \RuntimeException($platform.' 缺少 App Store ID');
                }
                if (($row['source'] ?? 'direct') !== 'app_store') {
                    $artifacts = $row['artifacts'] ?? null;
                    $downloads = $artifacts === null ? [['url' => $row['url'] ?? '']] : $artifacts;
                    if (!is_array($downloads) || !$downloads) {
                        throw new \RuntimeException($platform.' 缺少安装包');
                    }
                    foreach ($downloads as $artifact) {
                        $url = is_array($artifact) ? ($artifact['url'] ?? '') : '';
                        if (!is_string($url) || !filter_var($url, FILTER_VALIDATE_URL) || !in_array(parse_url($url, PHP_URL_SCHEME), ['http','https'], true)) {
                            throw new \RuntimeException($platform.' 下载地址无效');
                        }
                    }
                }
            }
        }
    }
}
