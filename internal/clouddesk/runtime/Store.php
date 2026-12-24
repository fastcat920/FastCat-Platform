<?php
declare(strict_types=1);
namespace CloudDesk;

// A request owns a private pipe to the platform. Only the Go host can access
// PostgreSQL. No files, session cookies, or database configuration are shared.
final class Store
{
    private const DEFAULTS = [
        'schema'=>2,'accounts'=>[], 'targets'=>[], 'versions'=>[],
        'publications'=>[], 'settings'=>['mode'=>'plain'], 'events'=>[], 'rates'=>[],
    ];

    public static function send(array $frame): void
    {
        $json=json_encode($frame,JSON_THROW_ON_ERROR|JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES);
        if (fwrite(STDOUT, $json."\n")!==strlen($json)+1) exit(1);
        fflush(STDOUT);
    }

    private static function exchange(string $op, mixed $value = null): mixed
    {
        self::send(['op'=>$op, 'value'=>$value]);
        $line = fgets(STDIN);
        if ($line === false) exit(1);
        return json_decode($line, true, 512, JSON_THROW_ON_ERROR);
    }

    public static function lock(string $key,string $busy): string
    {
        // Account and target edits take this lock briefly. Wait only before
        // any side effect, never retry a submitted operation.
        if (self::exchange('lock', $key)) return $key;
        if ($key === 'publish') {
            foreach ([10000,20000,40000,80000,160000] as $delay) {
                usleep($delay);
                if (self::exchange('lock', $key)) return $key;
            }
        }
        throw new ApiError($busy, 409);
    }

    public static function unlock(string $key): void
    {
        self::exchange('unlock', $key);
    }

    public function read(): array
    {
        return self::exchange('read') ?? self::DEFAULTS;
    }

    public function transaction(callable $callback, bool $write = true): mixed
    {
        if (!$write) {
            $state=$this->read();
            return $callback($state);
        }
        $previous=self::exchange('begin');
        $state=$previous ?? self::DEFAULTS;
        try {
            $result=$callback($state);
        } catch (\Throwable $error) {
            self::exchange('abort');
            throw $error;
        }
        if ($state === $previous) self::exchange('abort');
        else self::exchange('save', $state);
        return $result;
    }
    public static function id(array &$state, string $type): int
    {
        $state['sequences'][$type] = max($state['sequences'][$type] ?? 0, ...array_merge([0], array_map(fn ($r) => (int)$r['id'], $state[$type] ?? []))) + 1;
        return $state['sequences'][$type];
    }
    public static function find(array $state, string $type, int $id): array
    {
        foreach ($state[$type] ?? [] as $row) {
            if ((int)$row['id'] === $id) {
                return $row;
            }
        }
        throw new \RuntimeException('记录不存在');
    }
    public static function put(array &$state, string $type, array $row): array
    {
        foreach ($state[$type] as $i => $old) {
            if ((int)$old['id'] === (int)$row['id']) {
                $state[$type][$i] = $row;
                return $row;
            }
        }
        $state[$type][] = $row;
        return $row;
    }
    public static function event(array &$state, string $action, string $resource, string $status = 'success'): void
    {
        $state['events'][] = ['id' => bin2hex(random_bytes(8)),'action' => $action,'resource' => $resource,'status' => $status,'time' => time()];
        $state['events'] = array_slice($state['events'], -1000);
    }
}
