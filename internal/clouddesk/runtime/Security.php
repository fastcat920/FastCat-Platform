<?php

declare(strict_types=1);

namespace CloudDesk;

final class Security
{
    private string $key;
    public function __construct(string $encoded)
    {
        $this->key = base64_decode($encoded, true) ?: '';
        if (strlen($this->key) !== 32) throw new \RuntimeException('云资源密钥无效');
    }
    public function encrypt(string $value): string
    {
        $iv = random_bytes(12);
        $cipher = openssl_encrypt($value, 'aes-256-gcm', $this->key, OPENSSL_RAW_DATA, $iv, $tag);
        if ($cipher === false) {
            throw new \RuntimeException('加密失败');
        }
        return base64_encode($iv.$tag.$cipher);
    }
    public function decrypt(?string $value): string
    {
        if (!$value) {
            return '';
        }
        $raw = base64_decode($value, true);
        if ($raw === false || strlen($raw) < 28) {
            throw new \RuntimeException('密钥数据无效');
        }
        $plain = openssl_decrypt(substr($raw, 28), 'aes-256-gcm', $this->key, OPENSSL_RAW_DATA, substr($raw, 0, 12), substr($raw, 12, 16));
        if ($plain === false) {
            throw new \RuntimeException('凭证解密失败，请检查平台备份密钥');
        }
        return $plain;
    }
}
