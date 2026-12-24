<?php

declare(strict_types=1);

namespace CloudDesk;

final class Certificates
{
    public function __construct(private Store $store, private Notifications $notifications) {}

    public function listing(): array
    {
        $state = $this->store->read();
        $items = $state['certificates'] ?? [];
        usort($items, fn ($a, $b) => ($a['expires'] ?? PHP_INT_MAX) <=> ($b['expires'] ?? PHP_INT_MAX));
        return ['items'=>$items, 'channels'=>array_values(array_map(
            fn ($row)=>['id'=>$row['id'], 'name'=>$row['name']],
            array_filter($state['notification_channels'] ?? [], fn ($row)=>$row['enabled'])
        ))];
    }

    public static function domain(string $domain): string
    {
        $domain = trim($domain);
        if (filter_var($domain, FILTER_VALIDATE_IP)) {
            self::requirePublicIp($domain);
            return inet_ntop(inet_pton($domain));
        }
        $domain = strtolower(rtrim(trim($domain), '.'));
        if (!filter_var($domain, FILTER_VALIDATE_DOMAIN, FILTER_FLAG_HOSTNAME)
            || !preg_match('/\.[a-z][a-z0-9-]*$/D', $domain)
            || preg_match('/\.(localhost|local|internal|test|invalid|example|onion|arpa)$/D', $domain)) {
            throw new ApiError('请输入公网域名或 IP，不含协议或端口');
        }
        return $domain;
    }

    public function add(string $domain, int $channel, int $existing = 0): array
    {
        $domain = self::domain($domain);
        $saved = $this->store->transaction(function (&$state) use ($domain, $channel, $existing) {
            $items = $state['certificates'] ?? [];
            $old = $existing ? Store::find($state, 'certificates', $existing) : [];
            if (!$existing && count($items) >= 50) throw new ApiError('最多监控 50 个目标');
            foreach ($items as $row) if ($row['id'] !== $existing && $row['domain'] === $domain) throw new ApiError('该目标已在监控列表中', 409);
            if ($channel && $channel !== ($old['channel_id'] ?? 0) && !Store::find($state, 'notification_channels', $channel)['enabled']) throw new ApiError('通知渠道已停用');
            $id = $existing ?: Store::id($state, 'certificates');
            $state['certificates'] ??= [];
            return Store::put($state, 'certificates', ['id'=>$id, 'domain'=>$domain, 'channel_id'=>$channel] + (($old['domain'] ?? '') === $domain ? $old : []));
        });
        return $existing ? $saved : $this->check($saved['id']);
    }

    public function remove(int $id): bool
    {
        return $this->store->transaction(function (&$state) use ($id) {
            $state['certificates'] = array_values(array_filter($state['certificates'] ?? [], fn ($row)=>$row['id']!==$id));
            return true;
        });
    }

    private static function requirePublicIp(string $ip): void
    {
        if (!filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_GLOBAL_RANGE)
            || (str_contains($ip, ':') && !preg_match('/^[23][0-9a-f]{3}:/iD', $ip))
            || (!str_contains($ip, ':') && (int)explode('.', $ip)[0] >= 224)
            || preg_match('/^(192\.0\.0\.|192\.88\.99\.|2002:|2001::|2001:db8:)/i', $ip)) {
            throw new ApiError('目标含有非公网或保留地址');
        }
    }

    private static function probe(string $domain): array
    {
        $domain = self::domain($domain);
        $literal = filter_var($domain, FILTER_VALIDATE_IP) !== false;
        $records = $literal ? [] : @dns_get_record($domain.'.', DNS_A | DNS_AAAA);
        $addresses = $literal ? [$domain] : array_unique(array_filter(array_map(fn ($row)=>$row['ip'] ?? $row['ipv6'] ?? null, $records ?: [])));
        if (!$addresses) throw new ApiError('无法解析公网地址');
        foreach ($addresses as $ip) self::requirePublicIp($ip);
        $context = stream_context_create(['ssl'=>[
            'peer_name'=>$domain, 'SNI_enabled'=>!$literal, 'capture_peer_cert'=>true,
            'verify_peer'=>false, 'verify_peer_name'=>false,
        ]]);
        foreach (array_slice($addresses, 0, 2) as $ip) {
            $host = str_contains($ip, ':') ? '['.$ip.']' : $ip;
            $socket = @stream_socket_client('tcp://'.$host.':443', $errno, $error, 4, STREAM_CLIENT_CONNECT, $context);
            if (!$socket) continue;
            stream_set_timeout($socket, 4);
            $handshake = @stream_socket_enable_crypto($socket, true, STREAM_CRYPTO_METHOD_TLS_CLIENT);
            $certificate = $handshake ? (stream_context_get_options($socket)['ssl']['peer_certificate'] ?? null) : null;
            fclose($socket);
            $parsed = $certificate ? openssl_x509_parse($certificate) : false;
            if (isset($parsed['validTo_time_t'])) {
                return ['expires'=>$parsed['validTo_time_t'], 'issuer'=>(string)($parsed['issuer']['CN'] ?? ''), 'last_success'=>time()];
            }
        }
        throw new ApiError('TLS 连接失败或无法读取证书');
    }

    public function check(int $id): array
    {
        $lock=Store::lock('cert-'.$id,'正在检测，请稍后刷新');
        try {
            $row = Store::find($this->store->read(), 'certificates', $id);
            try {
                $result = self::probe($row['domain']) + ['error'=>''];
            } catch (ApiError $error) {
                $result = ['error'=>$error->getMessage()];
            }
            $row = $this->store->transaction(function (&$state) use ($id, $result, $row) {
                $current = Store::find($state, 'certificates', $id);
                if ($current['domain'] !== $row['domain']) throw new ApiError('监控目标已更改，请重新检测', 409);
                $row = $current;
                $row = $result + ['checked_at'=>time(), 'notify_error'=>''] + $row;
                Store::put($state, 'certificates', $row);
                return $row;
            });
            if ($row['error'] === '' && $row['channel_id']) $this->remind($row);
            return Store::find($this->store->read(), 'certificates', $id);
        } finally {
            Store::unlock($lock);
        }
    }

    private function remind(array $row): void
    {
        $seconds = $row['expires'] - time();
        $threshold = null;
        foreach ([0, 1, 3, 7, 14, 30] as $days) {
            if ($seconds <= $days * 86400) { $threshold = $days; break; }
        }
        if ($threshold === null) return;
        $key = implode(':', [$row['domain'], $row['channel_id'], $row['expires'], $threshold]);
        if (($row['last_notice'] ?? '') === $key) return;
        try {
            $status = $seconds <= 0 ? '已过期' : '剩余 '.ceil($seconds / 86400).' 天';
            $this->notifications->certificateAlert($row['channel_id'], "SSL 证书".$status."\n监控目标：".$row['domain']."\n到期：".gmdate('Y-m-d H:i:s', $row['expires'])." UTC", $key);
            $update = ['last_notice'=>$key];
        } catch (ApiError $error) {
            $update = ['notify_error'=>$error->getMessage()];
        }
        $this->store->transaction(function (&$state) use ($row, $update) {
            foreach ($state['certificates'] ?? [] as $current) {
                if ($current['id'] === $row['id']) Store::put($state, 'certificates', $update + $current);
            }
        });
    }

    public function run(): int
    {
        $count = 0;
        foreach ($this->store->read()['certificates'] ?? [] as $row) {
            if (($row['checked_at'] ?? 0) > time()-21600) continue;
            try { $this->check($row['id']); ++$count; break; }
            catch (ApiError $error) { continue; }
        }
        return $count;
    }
}
