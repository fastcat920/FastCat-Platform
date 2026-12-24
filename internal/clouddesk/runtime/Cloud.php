<?php

declare(strict_types=1);

namespace CloudDesk;

require_once __DIR__.'/Networks.php';
require_once __DIR__.'/Refunds.php';

final class CloudResponseError extends \RuntimeException
{
    public function __construct(string $message, public readonly string $providerCode='', public readonly string $requestId='', public readonly int $httpStatus=200) { parent::__construct(Http::safeError($message)); }
}
final class Http
{
    // The runtime exits after this request. Vendor errors sometimes echo
    // parameters, including the access key or a URL-encoded security token.
    private static array $redactions = [];
    public static function protect(array $keys): void
    {
        foreach ($keys as $key) {
            if (!is_string($key) || $key === '') continue;
            foreach ([$key, rawurlencode($key), urlencode($key)] as $value) {
                self::$redactions[$value] = '[已隐藏]';
            }
        }
    }
    public static function safeError(string $message): string
    {
        return strtr($message, self::$redactions);
    }
    public static $transport = null;
    public static array $lastTiming = [];
    public static function request(string $method, string $url, array $headers = [], string $body = '', int $limit = 33554432, int $timeout = 60, bool $reuse = false): array
    {
        self::$lastTiming = [];
        if (self::$transport) {
            return (self::$transport)($method, $url, $headers, $body);
        }
        if (!function_exists('curl_init')) {
            throw new \RuntimeException('云资源运行环境缺少 curl 扩展');
        }
        // Request-local handles retain connections; reset all request options between transfers.
        static $handles = [];
        $origin = parse_url($url, PHP_URL_SCHEME).'://'.parse_url($url, PHP_URL_HOST).':'.(parse_url($url, PHP_URL_PORT) ?: 443);
        if ($reuse && isset($handles[$origin])) { $handle=$handles[$origin];curl_reset($handle); }
        else $handle=curl_init();
        if ($reuse) {
            $handles[$origin]=$handle;curl_setopt($handle,CURLOPT_ENCODING,'');
            if (ini_get('curl.cainfo')!=='') curl_setopt($handle,CURLOPT_CAINFO,ini_get('curl.cainfo'));
        }
        $bytes = '';
        $size = 0;
        $tooLarge = false;
        curl_setopt_array($handle, [CURLOPT_URL => $url,CURLOPT_CUSTOMREQUEST => $method,CURLOPT_HTTPHEADER => array_map(fn ($k) => $k.': '.$headers[$k], array_keys($headers)),CURLOPT_CONNECTTIMEOUT => 8,CURLOPT_TIMEOUT => $timeout,CURLOPT_FOLLOWLOCATION => false,CURLOPT_PATH_AS_IS => true,CURLOPT_PROTOCOLS => CURLPROTO_HTTPS,CURLOPT_SSL_VERIFYPEER => true,CURLOPT_SSL_VERIFYHOST => 2,CURLOPT_WRITEFUNCTION => function ($ch, $chunk) use (&$bytes, &$size, &$tooLarge, $limit) {
            $size += strlen($chunk);
            if ($size > $limit) {
                $tooLarge = true;
                return 0;
            }
            $bytes .= $chunk;
            return strlen($chunk);
        }]);
        if ($body !== '' || in_array($method, ['POST','PUT','PATCH'], true)) {
            curl_setopt($handle, CURLOPT_POSTFIELDS, $body);
        }
        $ok = curl_exec($handle);
        $status = (int)curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
        $error = curl_errno($handle);
        if ($reuse) {
            $info = curl_getinfo($handle);
            $tls = defined('CURLINFO_APPCONNECT_TIME_T') ? (int)curl_getinfo($handle, CURLINFO_APPCONNECT_TIME_T) / 1000 : 0;
            self::$lastTiming = [
                'dns'=>(float)($info['namelookup_time'] ?? 0)*1000,
                'tcp'=>(float)($info['connect_time'] ?? 0)*1000,
                'tls'=>$tls,
                'first_byte'=>(float)($info['starttransfer_time'] ?? 0)*1000,
                'http'=>$status,
                'curl'=>$error,
            ];
        }
        if (!$reuse || $ok===false || $error || $tooLarge) { if ($reuse) unset($handles[$origin]);curl_close($handle); }
        if ($tooLarge) {
            throw new \RuntimeException('文件超过当前 32 MB 下载上限，请使用云厂商工具下载');
        }
        if ($error === 28) throw new \RuntimeException('云服务请求超时（28）。若正在提交变更，请先刷新核对云端状态再重试');
        if ($ok === false || $error) {
            throw new \RuntimeException('云服务连接失败，请检查网络与地域（'.$error.'）');
        }
        return ['status' => $status,'body' => $bytes];
    }
    public static function json(string $method, string $url, array $headers = [], array|string|null $body = null, int $timeout = 60, bool $reuse = false): array
    {
        if (is_array($body)) {
            $headers['Content-Type'] = 'application/json';
            $body = json_encode($body, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
        }
        $response = self::request($method, $url, $headers, $body ?? '', timeout:$timeout,reuse:$reuse);
        $data = json_decode($response['body'], true);
        if (!is_array($data)) {
            throw new \RuntimeException('云服务返回格式错误（HTTP '.$response['status'].'）');
        }
        if ($response['status'] < 200 || $response['status'] >= 300) {
            throw new CloudResponseError((string)($data['Message'] ?? $data['message'] ?? $data['errors'][0]['message'] ?? '云服务请求失败').'（HTTP '.$response['status'].'）',(string)($data['Code'] ?? $data['code'] ?? $data['errors'][0]['code'] ?? ''),(string)($data['RequestId'] ?? $data['requestId'] ?? ''),$response['status']);
        }
        return $data;
    }
}
final class Cloud
{
    public function __construct(private Security $security)
    {
    }
    public static function dnsTtlOptions(array $info): array
    {
        $minimum=max(1,min(86400,(int)($info['MinTtl'] ?? 600)));
        $values=[];
        $read=function(mixed $value,int $depth=0) use (&$read,&$values,$minimum): void {
            if ($depth>4) return;
            if (is_array($value)) { foreach ($value as $item) $read($item,$depth+1);return; }
            if (is_string($value) && str_starts_with(trim($value),'[')) { $decoded=json_decode($value,true);if(is_array($decoded))$read($decoded,$depth+1);return; }
            if ((is_int($value) || (is_string($value) && ctype_digit($value))) && (int)$value>=$minimum && (int)$value<=86400) $values[(int)$value]=(int)$value;
        };
        $read($info['AvailableTtls']['AvailableTtl'] ?? []);
        if (!$values) $read([$minimum,600,1800,3600,43200,86400]);
        return array_values($values);
    }
    public function credentials(array $account): array
    {
        if (!($account['enabled'] ?? false)) {
            throw new \RuntimeException('此云账号已停用');
        }
        $keys = array_map(fn ($v) => $this->security->decrypt($v), $account['credentials']);
        Http::protect($keys);
        return $keys;
    }
    public function rpc(array $account, string $action, array $params = [], string $region = '', string $service = 'ecs', string $method = 'GET', int $timeout = 60, bool $reuse = false, bool $queryPost = false): array
    {
        $params = array_diff_key($params, array_fill_keys(['Action','Format','Version','AccessKeyId','PublicKey','SecurityToken','Signature','SignatureMethod','SignatureVersion','SignatureNonce','Timestamp'], true));
        $keys = $this->credentials($account);
        $id = $keys['key'] ?? '';
        $secret = $keys['secret'] ?? '';
        $token = $keys['token'] ?? '';
        $provider = $account['provider'];
        if ($provider === 'aliyun') {
            $versions = ['vpc'=>'2016-04-28','ecs' => '2014-05-26','alidns' => '2015-01-09','business' => '2017-12-14','sts' => '2015-04-01'];
            $host = ['vpc'=>'vpc.aliyuncs.com','ecs' => 'ecs.aliyuncs.com','alidns' => 'alidns.cn-hangzhou.aliyuncs.com','business' => ($account['site'] ?? 'china') === 'international' ? 'business.ap-southeast-1.aliyuncs.com' : 'business.aliyuncs.com','sts' => 'sts.aliyuncs.com'][$service] ?? throw new \RuntimeException('服务无效');
            $query = array_merge(['Format' => 'JSON','Version' => $versions[$service],'AccessKeyId' => $id,'SignatureMethod' => 'HMAC-SHA1','SignatureVersion' => '1.0','SignatureNonce' => bin2hex(random_bytes(16)),'Timestamp' => gmdate('Y-m-d\TH:i:s\Z'),'Action' => $action], $params);
            if ($token) {
                $query['SecurityToken'] = $token;
            }
            // RPC list values use numbered dot notation, not JSON query strings.
            $flat = [];
            $flatten = function ($value, $prefix) use (&$flatten, &$flat) {
                if (is_array($value)) {
                    foreach ($value as $k => $v) {
                        $flatten($v, $prefix.'.'.(is_int($k) ? $k + 1 : $k));
                    }
                } elseif ($value !== null) {
                    $flat[$prefix] = is_bool($value) ? ($value ? 'true' : 'false') : (string)$value;
                }
            };
            foreach ($query as $k => $v) {
                $flatten($v, $k);
            }
            ksort($flat);
            $canonical = http_build_query($flat, '', '&', PHP_QUERY_RFC3986);
            $flat['Signature'] = base64_encode(hash_hmac('sha1', $method.'&%2F&'.rawurlencode($canonical), $secret.'&', true));
            $encoded = http_build_query($flat, '', '&', PHP_QUERY_RFC3986);
            // The generated GTM SDK places RPC parameters in the query even for POST.
            $data = $method === 'POST'
                ? Http::json('POST', 'https://'.$host.'/'.($queryPost?'?'.$encoded:''), ['Content-Type'=>'application/x-www-form-urlencoded'], $queryPost?'':$encoded, $timeout, $reuse)
                : Http::json('GET', 'https://'.$host.'/?'.$encoded, timeout:$timeout,reuse:$reuse);
            if (isset($data['Code']) && !in_array((string)$data['Code'], ['200','Success'], true)) {
                throw new CloudResponseError($data['Code'].'：'.($data['Message'] ?? '请求失败'),(string)$data['Code'],(string)($data['RequestId'] ?? ''),200);
            }
            if (($data['Success'] ?? true) === false) {
                throw new CloudResponseError($data['Message'] ?? '请求失败',(string)($data['Code'] ?? ''),(string)($data['RequestId'] ?? ''),200);
            }
            return $data;
        }
        if ($provider === 'tencent') {
            $billing = $service === 'billing';
            $partner = $service === 'intlpartnersmgt';
            $service = $partner ? 'intlpartnersmgt' : ($billing ? 'billing' : ($service === 'vpc' ? 'vpc' : 'cvm'));
            $host = $service.'.tencentcloudapi.com';
            if ($billing && ($account['site'] ?? 'china') === 'international') {
                $host = 'billing.intl.tencentcloudapi.com';
            }
            if ($partner) $host = 'intlpartnersmgt.intl.tencentcloudapi.com';
            $timestamp = time();
            $date = gmdate('Y-m-d', $timestamp);
            $payload = json_encode((object)$params, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
            $scope = $date.'/'.$service.'/tc3_request';
            $canonical = "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:".$host."\nx-tc-action:".strtolower($action)."\n\ncontent-type;host;x-tc-action\n".hash('sha256', $payload);
            $signKey = hash_hmac('sha256', $date, 'TC3'.$secret, true);
            foreach ([$service,'tc3_request'] as $part) {
                $signKey = hash_hmac('sha256', $part, $signKey, true);
            }
            $signature = hash_hmac('sha256', "TC3-HMAC-SHA256\n$timestamp\n$scope\n".hash('sha256', $canonical), $signKey);
            $headers = ['Host' => $host,'Content-Type' => 'application/json; charset=utf-8','X-TC-Action' => $action,'X-TC-Timestamp' => (string)$timestamp,'X-TC-Version' => $partner ? '2022-09-28' : ($billing ? '2018-07-09' : '2017-03-12'),'Authorization' => 'TC3-HMAC-SHA256 Credential='.$id.'/'.$scope.', SignedHeaders=content-type;host;x-tc-action, Signature='.$signature];
            if ($region) {
                $headers['X-TC-Region'] = $region;
            }
            if ($token) {
                $headers['X-TC-Token'] = $token;
            }
            $data = Http::json('POST', 'https://'.$host.'/', $headers, $payload, $timeout, $reuse)['Response'] ?? [];
            if (isset($data['Error'])) {
                throw new \RuntimeException(Http::safeError(($data['Error']['Code'] ?? 'Error').'：'.($data['Error']['Message'] ?? '请求失败')));
            }
            return $data;
        }
        if ($provider !== 'ucloud') {
            throw new \RuntimeException('不支持此云厂商');
        }
        $query = array_merge(['Action' => $action,'PublicKey' => $id], $params);
        ksort($query);
        $sign = '';
        foreach ($query as $k => $v) {
            $sign .= $k.(is_array($v) ? json_encode($v, JSON_UNESCAPED_SLASHES) : $v);
        }
        $query['Signature'] = sha1($sign.$secret);
        $host = ($account['site'] ?? 'china') === 'international' ? 'api.ucloud-global.com' : 'api.ucloud.cn';
        $data = Http::json('GET', 'https://'.$host.'/?'.http_build_query($query, '', '&', PHP_QUERY_RFC3986));
        if ((int)($data['RetCode'] ?? -1) !== 0) {
            throw new \RuntimeException(Http::safeError(($data['Message'] ?? 'UCloud 请求失败').'（'.($data['RetCode'] ?? 'unknown').'）'));
        }
        return $data;
    }
    private function number(mixed $value): float
    {
        return (float)str_replace([',',' '], '', (string)$value);
    }
    public static function billingPeriods(?int $timestamp = null): array
    {
        $now = (new \DateTimeImmutable('@'.($timestamp ?? time())))->setTimezone(new \DateTimeZone('UTC'));
        $start = $now->modify('first day of this month')->setTime(0,0);
        return [$start->format('Y-m'),$start->modify('-1 month')->format('Y-m')];
    }

    public function billing(array $account): array
    {
        [$month,$previous] = self::billingPeriods();
        if ($account['provider'] === 'aliyun') {
            $balance = $this->rpc($account, 'QueryAccountBalance', [], service:'business')['Data'] ?? [];
            $amounts = [];
            foreach ([$month,$previous] as $period) {
                $bill = $this->rpc($account, 'QueryBillOverview', ['BillingCycle' => $period], service:'business');
                $items = $bill['Data']['Items']['Item'] ?? [];
                if (isset($items['PretaxAmount']) || isset($items['AfterTaxAmount'])) {
                    $items = [$items];
                }
                $amounts[] = array_sum(array_map(fn ($r) => $this->number($r['PretaxAmount'] ?? $r['AfterTaxAmount'] ?? 0), $items));
            }
            return ['balance' => $this->number($balance['AvailableAmount'] ?? $balance['AvailableCashAmount'] ?? 0),'currency' => $balance['Currency'] ?? 'CNY','current' => $amounts[0],'previous' => $amounts[1],'synced_at' => time()];
        }
        if ($account['provider'] === 'tencent') {
            $balance = $this->rpc($account, 'DescribeAccountBalance', [], service:'billing');
            $amounts = [];
            $details = [];
            $partnerLast = 0.0;
            $partnerKnown = count(array_filter($account['billing']['query_details'] ?? [],fn ($row)=>($row['endpoint'] ?? '') === 'intlpartnersmgt.intl.tencentcloudapi.com')) > 0;
            foreach ([$month,$previous] as $period) {
                $bill = $this->rpc($account, 'DescribeBillSummaryByProduct',
                    ['BeginTime'=>$period,'EndTime'=>$period], service:'billing');
                if ((int)($bill['Ready'] ?? 0) !== 1) {
                    throw new \RuntimeException('腾讯云账单尚未就绪，请稍后重试');
                }
                $total = $bill['SummaryTotal']['RealTotalCost'] ?? $bill['SummaryTotal']['realTotalCost'] ?? null;
                if ($total === null || !is_numeric(str_replace(',', '', (string)$total))) {
                    throw new \RuntimeException('腾讯云未返回 '.$period.' 账单总金额，请核对账单权限后重试（请求编号：'.($bill['RequestId'] ?? '未返回').'）');
                }
                $action = 'DescribeBillSummaryByProduct';
                $endpoint = ($account['site'] ?? 'china') === 'international' ? 'billing.intl.tencentcloudapi.com' : 'billing.tencentcloudapi.com';
                $partnerError = null;
                if (($account['site'] ?? 'china') === 'international' && $this->number($total) == 0) {
                    // Partner customers have a separate L1 ledger. Do not add the two ledgers.
                    try {
                        for ($attempt = 0; $attempt < 3; ++$attempt) {
                            $wait = 1.2 - (microtime(true) - $partnerLast);
                            if ($wait > 0) usleep((int)ceil($wait * 1000000));
                            try {
                                $partnerBill = $this->rpc($account,'DescribeBillSummary',['Month'=>$period,'GroupType'=>'product'],service:'intlpartnersmgt');
                                break;
                            } catch (\RuntimeException $failure) {
                                if ($attempt === 2 || !str_contains($failure->getMessage(),'RequestLimitExceeded')) throw $failure;
                            } finally {
                                // Space requests from completion, not from the previous start time.
                                $partnerLast = microtime(true);
                            }
                        }
                        if (!isset($partnerBill['SummaryDetail']) || !is_array($partnerBill['SummaryDetail'])) throw new \RuntimeException('合作伙伴账单未返回明细');
                        $partnerTotal = 0.0;
                        foreach ($partnerBill['SummaryDetail'] as $row) {
                            if (!isset($row['TotalCost']) || !is_numeric(str_replace(',','',(string)$row['TotalCost']))) throw new \RuntimeException('合作伙伴账单金额格式无效');
                            $partnerTotal += $this->number($row['TotalCost']);
                        }
                        $partnerKnown = true;
                        $total = $partnerTotal;
                        $bill = ['Ready'=>1,'RequestId'=>$partnerBill['RequestId'] ?? '', 'SummaryTotal'=>['TotalCost'=>$total],'SummaryOverview'=>$partnerBill['SummaryDetail']];
                        $action = 'DescribeBillSummary';
                        $endpoint = 'intlpartnersmgt.intl.tencentcloudapi.com';
                    } catch (\RuntimeException $error) {
                        // Only non-partner authorization failures may fall back to the ordinary ledger.
                        if ($partnerKnown || !preg_match('/AuthFailure|UnauthorizedOperation|UnsupportedOperation/', $error->getMessage())) {
                            throw new \RuntimeException($period.' 合作伙伴账单查询失败，未保存本次零金额，请重试：'.$error->getMessage());
                        }
                        $partnerError = $error->getMessage();
                    }
                }
                $amounts[] = $this->number($total);
                $fields = ['RealTotalCost','realTotalCost','TotalCost','CashPayAmount','IncentivePayAmount','VoucherPayAmount','TransferPayAmount'];
                $details[] = [
                    'month'=>$period,'action'=>$action,'partner_query_error'=>$partnerError,
                    'endpoint'=>$endpoint,
                    'ready'=>$bill['Ready'],'request_id'=>$bill['RequestId'] ?? '',
                    'total'=>array_intersect_key($bill['SummaryTotal'],array_flip($fields)),
                    'products'=>array_map(fn ($row)=>array_intersect_key($row,array_flip(array_merge($fields,['BusinessCodeName','BusinessCode','BillMonth','GroupKey','GroupValue']))),$bill['SummaryOverview'] ?? []),
                ];
            }
            return ['balance' => $this->number($balance['RealBalance'] ?? $balance['Balance'] ?? 0) / 100,'currency' => ($account['site'] ?? 'china') === 'international' ? 'USD' : 'CNY','current' => $amounts[0],'previous' => $amounts[1],'synced_at' => time(),'query_details'=>$details];
        }
        $balance = $this->rpc($account, 'GetBalance');
        $amounts = [];
        foreach ([$month,$previous] as $period) {
            $paid = $this->rpc($account, 'ListUBillOverview', ['BillingCycle' => $period,'Dimension' => 'product','HideUnpaid' => 1]);
            $unpaid = $this->rpc($account, 'ListUBillOverview', ['BillingCycle' => $period,'Dimension' => 'product','HideUnpaid' => 0]);
            $amounts[] = $this->number($paid['TotalPaidAmount'] ?? 0) + $this->number($unpaid['TotalUnpaidAmount'] ?? 0);
        }
        return ['balance' => $this->number($balance['AccountInfo']['AmountAvailable'] ?? $balance['AccountInfo']['Amount'] ?? $balance['AmountAvailable'] ?? $balance['Amount'] ?? 0),'currency' => ($account['site'] ?? 'china') === 'international' ? 'USD' : 'CNY','current' => $amounts[0],'previous' => $amounts[1],'synced_at' => time()];
    }
    public function regions(array $account): array
    {
        $data = $this->rpc($account, $account['provider'] === 'ucloud' ? 'GetRegion' : 'DescribeRegions');
        $items = $account['provider'] === 'aliyun' ? ($data['Regions']['Region'] ?? []) : ($data['RegionSet'] ?? $data['Regions'] ?? []);
        $rows = [];
        foreach ($items as $r) {
            $id = $r['RegionId'] ?? $r['Region'] ?? '';
            if ($id) {
                $rows[$id] = ['id' => $id,'name' => $r['LocalName'] ?? $r['RegionName'] ?? $id];
            }
        }
        return array_values($rows);
    }
    private function renewalAttributes(array $account, string $region, array $ids): array
    {
        if (!$ids) return [];
        $data = $this->rpc($account,'DescribeInstanceAutoRenewAttribute',['RegionId'=>$region,'InstanceId'=>implode(',',$ids),'PageSize'=>100],$region);
        $result = [];
        foreach ($data['InstanceRenewAttributes']['InstanceRenewAttribute'] ?? [] as $row) $result[$row['InstanceId']]=$row;
        return $result;
    }
    public function setInstanceRenewal(array $account, string $region, string $id, bool $enabled): array
    {
        $aliyun = $account['provider'] === 'aliyun';
        if (!$aliyun && $account['provider'] !== 'tencent') throw new ApiError('此厂商暂不支持自动续费');
        $data = $this->rpc($account,'DescribeInstances',$aliyun ? ['RegionId'=>$region,'InstanceIds'=>json_encode([$id])] : ['InstanceIds'=>[$id]],$region);
        $rows = $aliyun ? ($data['Instances']['Instance'] ?? []) : ($data['InstanceSet'] ?? []);
        $row = $rows[0] ?? [];
        if (($row['InstanceId'] ?? '') !== $id) throw new ApiError('未找到目标实例，请刷新列表');
        if (($row['InstanceChargeType'] ?? '') !== ($aliyun ? 'PrePaid' : 'PREPAID')) throw new ApiError('仅包年包月实例支持自动续费');
        if ($aliyun) {
            $attributes = $this->renewalAttributes($account,$region,[$id])[$id] ?? [];
            if (!isset($attributes['RenewalStatus'])) throw new ApiError('无法读取当前续费状态，未提交修改');
            $params=['RegionId'=>$region,'InstanceId'=>$id,'RenewalStatus'=>$enabled ? 'AutoRenewal' : 'Normal'];
            if ($enabled) {
                if ($attributes['RenewalStatus']==='NotRenewal') $this->rpc($account,'ModifyInstanceAutoRenewAttribute',['RegionId'=>$region,'InstanceId'=>$id,'RenewalStatus'=>'Normal'],$region,method:'POST');
                $params['Duration']=max(1,(int)($attributes['Duration'] ?? 1));
                $params['PeriodUnit']=($attributes['PeriodUnit'] ?? '') ?: 'Month';
            }
            $this->rpc($account,'ModifyInstanceAutoRenewAttribute',$params,$region,method:'POST');
            $fresh=$this->renewalAttributes($account,$region,[$id])[$id] ?? [];
            $actual=in_array($fresh['RenewalStatus'] ?? '',['AutoRenewal','Normal','NotRenewal'],true) ? $fresh['RenewalStatus']==='AutoRenewal' : null;
        } else {
            $this->rpc($account,'ModifyInstancesRenewFlag',['InstanceIds'=>[$id],'RenewFlag'=>$enabled ? 'NOTIFY_AND_AUTO_RENEW' : 'NOTIFY_AND_MANUAL_RENEW'],$region);
            $fresh=$this->rpc($account,'DescribeInstances',['InstanceIds'=>[$id]],$region)['InstanceSet'][0] ?? [];
            $flag=$fresh['RenewFlag'] ?? '';
            $actual=in_array($flag,['NOTIFY_AND_AUTO_RENEW','NOTIFY_AND_MANUAL_RENEW','DISABLE_NOTIFY_AND_MANUAL_RENEW'],true) ? $flag==='NOTIFY_AND_AUTO_RENEW' : null;
        }
        return ['confirmed'=>$actual === $enabled,'auto_renew'=>$actual];
    }

    public function instances(array $account, string $region, int $page, string $project = ''): array
    {
        $p = $account['provider'];
        $params = $p === 'aliyun' ? ['RegionId' => $region,'PageNumber' => $page,'PageSize' => 20] : ($p === 'tencent' ? ['Offset' => ($page - 1) * 20,'Limit' => 20] : array_filter(['Region' => $region,'Offset' => ($page - 1) * 20,'Limit' => 20,'ProjectId' => $project], fn ($v) => $v !== ''));
        $data = $this->rpc($account, $p === 'ucloud' ? 'DescribeUHostInstance' : 'DescribeInstances', $params, $region);
        $items = $data['Instances']['Instance'] ?? $data['InstanceSet'] ?? $data['UHostSet'] ?? [];
        $rows = [];
        $renewals = []; $renewalError = '';
        if ($p === 'aliyun') {
            $ids=array_column(array_filter($items,fn ($row)=>($row['InstanceChargeType'] ?? '')==='PrePaid'),'InstanceId');
            try { $renewals=$this->renewalAttributes($account,$region,$ids); }
            catch (\RuntimeException $error) { $renewalError='续费状态读取失败，请检查权限后刷新'; }
        }
        foreach ($items as $r) {
            $ip = $r['PublicIpAddress']['IpAddress'] ?? $r['PublicIpAddresses'] ?? [];
            if ($p === 'ucloud') {
                $ip = array_column(array_filter($r['IPSet'] ?? [], fn ($i) => ($i['Type'] ?? '') !== 'Private'), 'IP');
            }
            $rows[] = ['id' => $r['InstanceId'] ?? $r['UHostId'],'name' => $r['InstanceName'] ?? $r['Name'] ?? '未命名','status' => $r['Status'] ?? $r['InstanceState'] ?? $r['State'] ?? '','ip' => implode(', ', $ip),'private_ip' => implode(', ', $p === 'ucloud' ? array_column(array_filter($r['IPSet'] ?? [], fn ($i) => ($i['Type'] ?? '') === 'Private'), 'IP') : ($r['VpcAttributes']['PrivateIpAddress']['IpAddress'] ?? $r['PrivateIpAddresses'] ?? $r['InnerIpAddress']['IpAddress'] ?? [])),'cpu' => $r['Cpu'] ?? $r['CPU'] ?? null,'memory' => isset($r['Memory']) ? $r['Memory'] / ($p === 'tencent' ? 1 : 1024) : null,'zone' => $r['ZoneId'] ?? $r['Placement']['Zone'] ?? $r['Zone'] ?? '','expires' => $r['ExpiredTime'] ?? $r['ExpireTime'] ?? null];
            $index=array_key_last($rows);
            $rows[$index]['renewal_supported']=in_array($p,['aliyun','tencent'],true) && ($r['InstanceChargeType'] ?? '')===($p==='aliyun' ? 'PrePaid' : 'PREPAID');
            $flag=$p==='aliyun' ? ($renewals[$r['InstanceId']]['RenewalStatus'] ?? '') : ($r['RenewFlag'] ?? '');
            $known=in_array($flag,$p==='aliyun' ? ['AutoRenewal','Normal','NotRenewal'] : ['NOTIFY_AND_AUTO_RENEW','NOTIFY_AND_MANUAL_RENEW','DISABLE_NOTIFY_AND_MANUAL_RENEW'],true);
            $rows[$index]['auto_renew']=$known ? in_array($flag,['AutoRenewal','NOTIFY_AND_AUTO_RENEW'],true) : null;
            $rows[$index]['renewal_error']=$renewalError;
            $rows[$index]['charge_type']=$r['InstanceChargeType'] ?? '';
            $rows[$index]+=self::instanceState($rows[$index]['status']);
        }
        return ['items' => $rows,'total' => (int)($data['TotalCount'] ?? count($rows))];
    }
    public function instanceCount(array $account, string $region): int
    {
        if (!in_array($account['provider'], ['aliyun','tencent'], true)) throw new ApiError('此云厂商暂不支持地域统计');
        $params = $account['provider'] === 'aliyun'
            ? ['RegionId'=>$region, 'PageNumber'=>1, 'PageSize'=>1]
            : ['Offset'=>0, 'Limit'=>1];
        $data = $this->rpc($account, 'DescribeInstances', $params, $region, timeout:8);
        if (!isset($data['TotalCount']) || !is_numeric($data['TotalCount'])) throw new ApiError('云端未返回实例数量');
        return (int)$data['TotalCount'];
    }

    public function securityGroups(array $account, string $region, int $page): array
    {
        if ($account['provider'] === 'aliyun') {
            $data = $this->rpc($account, 'DescribeSecurityGroups', ['RegionId'=>$region,'PageNumber'=>$page,'PageSize'=>20], $region);
            $groups = $data['SecurityGroups']['SecurityGroup'] ?? [];
        } elseif ($account['provider'] === 'tencent') {
            $data = $this->rpc($account, 'DescribeSecurityGroups', ['Offset'=>(string)(($page-1)*20),'Limit'=>'20'], $region, service:'vpc');
            $groups = $data['SecurityGroupSet'] ?? [];
        } else throw new ApiError('此云厂商暂不支持安全组管理');
        return ['total'=>(int)($data['TotalCount'] ?? count($groups)), 'items'=>array_map(fn ($row)=>[
            'id'=>$row['SecurityGroupId'], 'name'=>$row['SecurityGroupName'] ?? '',
            'description'=>$row['Description'] ?? $row['SecurityGroupDesc'] ?? '', 'vpc'=>$row['VpcId'] ?? '',
        ], $groups)];
    }
    public function createSecurityGroup(array $account, string $region, string $name, string $description, string $vpc, string $token): array
    {
        if ($account['provider'] === 'aliyun') {
            if ($vpc === '') throw new ApiError('请先选择交换机以确定 VPC');
            $data = $this->rpc($account,'CreateSecurityGroup',['RegionId'=>$region,'VpcId'=>$vpc,'SecurityGroupName'=>$name,'Description'=>$description,'ClientToken'=>$token],$region,method:'POST');
            $id = $data['SecurityGroupId'] ?? '';
        } elseif ($account['provider'] === 'tencent') {
            $data = $this->rpc($account,'CreateSecurityGroup',['GroupName'=>$name,'GroupDescription'=>$description],$region,service:'vpc');
            $id = $data['SecurityGroup']['SecurityGroupId'] ?? '';
        } else throw new ApiError('该云厂商暂不支持创建安全组');
        if ($id === '') throw new ApiError('云端未返回安全组 ID，请刷新列表核对');
        return ['id'=>$id,'name'=>$name];
    }

    public function applySecurityTemplate(array $account, string $region, string $group, string $template): void
    {
        $ports = [];
        foreach (array_unique(explode(',', $template)) as $name) {
            $ports = array_merge($ports, match ($name) {
                'linux'=>[22], 'windows'=>[3389], 'web'=>[80,443],
                'empty'=>[], default=>throw new ApiError('安全组模板无效'),
            });
        }
        $ports = array_values(array_unique($ports));
        if (!$ports) return;
        $existing = $this->securityGroupRules($account,$region,$group);
        if ($account['provider'] === 'tencent') {
            $ingress = array_map(fn ($port)=>['Protocol'=>'TCP','Port'=>(string)$port,'CidrBlock'=>'0.0.0.0/0','Action'=>'ACCEPT','PolicyDescription'=>'Cloud Desk template'], $ports);
            $egress = [['Protocol'=>'ALL','Port'=>'ALL','CidrBlock'=>'0.0.0.0/0','Action'=>'ACCEPT','PolicyDescription'=>'Cloud Desk outbound']];
            foreach (['Ingress'=>$ingress,'Egress'=>$egress] as $direction=>$rules) {
                if ($direction === 'Egress') $existing = $this->securityGroupRules($account,$region,$group);
                $current = $existing[$direction === 'Ingress' ? '入站' : '出站'] ?? [];
                $rules = array_values(array_filter($rules, function ($rule) use ($current) {
                    foreach ($current as $old) {
                        if (strtoupper($old['Protocol'] ?? '') === $rule['Protocol'] && (string)($old['Port'] ?? '') === $rule['Port'] && ($old['CidrBlock'] ?? '') === $rule['CidrBlock'] && strtoupper($old['Action'] ?? '') === 'ACCEPT') return false;
                    }
                    return true;
                }));
                if (!$rules) continue;
                $policy = [$direction=>$rules];
                if (!empty($existing['version'])) $policy['Version'] = (string)$existing['version'];
                try {
                    $this->rpc($account,'CreateSecurityGroupPolicies',['SecurityGroupId'=>$group,'SecurityGroupPolicySet'=>$policy],$region,service:'vpc');
                } catch (\Throwable $error) {
                    throw new ApiError(($direction === 'Ingress' ? '入站' : '出站').'规则添加失败，已完成的规则会保留，可重试补齐：'.$error->getMessage());
                }
            }
            return;
        }
        if ($account['provider'] !== 'aliyun') throw new ApiError('云厂商不支持');
        foreach ($ports as $port) {
            $this->rpc($account,'AuthorizeSecurityGroup',['RegionId'=>$region,'SecurityGroupId'=>$group,'IpProtocol'=>'tcp','PortRange'=>"$port/$port",'SourceCidrIp'=>'0.0.0.0/0','Policy'=>'accept','Priority'=>1,'Description'=>'Cloud Desk template'],$region,method:'POST');
        }
        $this->rpc($account,'AuthorizeSecurityGroupEgress',['RegionId'=>$region,'SecurityGroupId'=>$group,'IpProtocol'=>'all','PortRange'=>'-1/-1','DestCidrIp'=>'0.0.0.0/0','Policy'=>'accept','Priority'=>1,'Description'=>'Cloud Desk outbound'],$region,method:'POST');
    }

    public function securityGroupRules(array $account, string $region, string $id): array
    {
        if ($account['provider'] === 'aliyun') {
            $data = $this->rpc($account, 'DescribeSecurityGroupAttribute', ['RegionId'=>$region,'SecurityGroupId'=>$id,'Direction'=>'all'], $region);
            return $data['Permissions']['Permission'] ?? [];
        }
        if ($account['provider'] === 'tencent') {
            $data = $this->rpc($account, 'DescribeSecurityGroupPolicies', ['SecurityGroupId'=>$id], $region, service:'vpc');
            $rules = $data['SecurityGroupPolicySet'] ?? [];
            return ['入站'=>$rules['Ingress'] ?? [], '出站'=>$rules['Egress'] ?? [], 'version'=>$rules['Version'] ?? null];
        }
        throw new ApiError('此云厂商暂不支持安全组管理');
    }
    public static function securityPorts(string $input): array
    {
        $parts=explode(',',str_replace('，',',',trim($input)));
        if (count($parts)>50) throw new ApiError('每次最多填写 50 个端口或范围');
        $result=[];
        foreach ($parts as $part) {
            if (!preg_match('/^(\d{1,5})(?:\s*-\s*(\d{1,5}))?$/D',trim($part),$m)) throw new ApiError('端口格式无效，请填写如 22,80,443,8000-9000');
            $start=(int)$m[1];$end=(int)($m[2] ?? $start);
            if ($start<1 || $end<$start || $end>65535) throw new ApiError('端口范围须在 1 至 65535 之间，且起始值不能大于结束值');
            $result[$start===$end ? (string)$start : "$start-$end"]=true;
        }
        return array_map('strval',array_keys($result));
    }
    public function editSecurityRule(array $account, string $region, string $group, array $rule): array
    {
        [$ip, $bits] = array_pad(explode('/', $rule['cidr'], 2), 2, '');
        $ipv6 = filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false;
        if (!filter_var($ip, FILTER_VALIDATE_IP) || !ctype_digit($bits) || (int)$bits > ($ipv6 ? 128 : 32)) {
            throw new ApiError('请输入有效的 IPv4 或 IPv6 CIDR');
        }
        $protocol = $rule['protocol'];
        if (!in_array($protocol, ['TCP','UDP','ALL','ICMP','ICMPV6','GRE'], true) || !in_array($rule['policy'], ['allow','deny'], true) || !in_array($rule['direction'], ['in','out'], true)) throw new ApiError('规则类型无效');
        $portList=in_array($protocol,['TCP','UDP'],true) ? self::securityPorts($rule['port']) : ['ALL'];
        if ($rule['id']!=='' && count($portList)>1) throw new ApiError('编辑单条规则时请保留单个端口或范围；多个端口请使用添加规则');
        $ports=explode('-',$portList[0]);$start=(int)$ports[0];$end=(int)($ports[1] ?? $start);
        $out = $rule['direction'] === 'out';
        if ($account['provider'] === 'aliyun') {
            if ($rule['id'] !== '' && !preg_match('/^sgr-[a-z0-9]+$/iD', $rule['id'])) throw new ApiError('规则 ID 无效');
            $addressField = ($ipv6 ? 'Ipv6' : '').($out ? 'DestCidrIp' : 'SourceCidrIp');
            $operation = $rule['id'] === '' ? ($out ? 'AuthorizeSecurityGroupEgress' : 'AuthorizeSecurityGroup') : ($out ? 'ModifySecurityGroupEgressRule' : 'ModifySecurityGroupRule');
            if (count($portList)>1) {
                $results=[];
                foreach ($portList as $port) {
                    try {
                        $response=$this->editSecurityRule($account,$region,$group,array_replace($rule,['port'=>$port]));
                        $results[]=['port'=>$port,'status'=>'success','request_id'=>$response['RequestId'] ?? null];
                    } catch (\RuntimeException $error) {
                        $results[]=['port'=>$port,'status'=>'unconfirmed','error'=>$error->getMessage()];
                        // Stop after an error: a timed-out write may already have taken effect.
                        foreach (array_slice($portList,count($results)) as $remaining) $results[]=['port'=>$remaining,'status'=>'skipped'];
                        break;
                    }
                }
                return ['results'=>$results];
            }
            return $this->rpc($account, $operation, [
                'RegionId'=>$region, 'SecurityGroupId'=>$group, 'SecurityGroupRuleId'=>$rule['id'],
                'IpProtocol'=>strtolower($protocol), 'PortRange'=>in_array($protocol,['TCP','UDP'],true) ? "$start/$end" : '-1/-1',
                $addressField=>$rule['cidr'], 'Policy'=>$rule['policy'] === 'allow' ? 'accept' : 'drop',
                'Priority'=>$rule['priority'], 'Description'=>$rule['description'],
            ], $region, method:'POST');
        }
        if ($account['provider'] === 'tencent') {
            if (($rule['id'] !== '' && !ctype_digit($rule['id'])) || !ctype_digit($rule['version']) || (int)$rule['version'] < 1) throw new ApiError('规则索引或版本无效，请刷新');
            $policy = [
                'PolicyIndex'=>(int)$rule['id'], 'Protocol'=>$protocol, 'Port'=>!in_array($protocol,['TCP','UDP'],true) ? 'ALL' : ($start === $end ? (string)$start : "$start-$end"),
                $ipv6 ? 'Ipv6CidrBlock' : 'CidrBlock'=>$rule['cidr'],
                'Action'=>$rule['policy'] === 'allow' ? 'ACCEPT' : 'DROP', 'PolicyDescription'=>$rule['description'],
            ];
            if ($rule['id'] === '') unset($policy['PolicyIndex']);
            $policies=array_map(fn($port)=>array_replace($policy,['Port'=>$port]),$portList);
            try { $response=$this->rpc($account, $rule['id'] === '' ? 'CreateSecurityGroupPolicies' : 'ReplaceSecurityGroupPolicy', [
                'SecurityGroupId'=>$group, 'SecurityGroupPolicySet'=>['Version'=>$rule['version'], ($out ? 'Egress' : 'Ingress')=>$policies],
            ], $region, service:'vpc'); }
            catch (\RuntimeException $error) {
                if (count($portList)===1) throw $error;
                return ['results'=>array_map(fn($port)=>['port'=>$port,'status'=>'unconfirmed','error'=>$error->getMessage()],$portList)];
            }
            if (count($portList)>1) return ['results'=>array_map(fn($port)=>['port'=>$port,'status'=>'success','request_id'=>$response['RequestId'] ?? null],$portList)];
            return $response;
        }
        throw new ApiError('此云厂商暂不支持编辑安全组');
    }

    public function serverOptions(array $account, string $region, string $section, string $zone): array
    {
        $aliyun = $account['provider'] === 'aliyun';
        if (!$aliyun && $account['provider'] !== 'tencent') throw new ApiError('云厂商不支持');
        if (in_array($section,['vpcs','subnets'],true)) {
            $catalog=(new Networks($this))->catalog($account,$region,$section);
            return $section==='vpcs' ? $catalog['vpcs'] : array_values(array_filter($catalog['subnets'],fn ($row)=>$zone==='' || $row['zone']===$zone));
        }
        if ($section === 'groups') {
            $items = [];
            for ($page=1; $page<=50; ++$page) {
                $result = $this->securityGroups($account,$region,$page);
                foreach ($result['items'] as $row) $items[]=['value'=>$row['id'],'label'=>$row['name'] ?: $row['id'],'vpc'=>$row['vpc']];
                if (count($items)>=$result['total']) return $items;
            }
            throw new ApiError('安全组过多，请缩小资源范围');
        }
        $specs = $aliyun ? [
            'zones'=>['DescribeZones',[],['Zones','Zone'],'ZoneId','LocalName'],
            'images'=>['DescribeImages',['ImageOwnerAlias'=>'system','PageSize'=>100],['Images','Image'],'ImageId','ImageName'],
            'types'=>['DescribeInstanceTypes',[],['InstanceTypes','InstanceType'],'InstanceTypeId','InstanceTypeId'],
        ] : [
            'zones'=>['DescribeZones',[],['ZoneSet'],'Zone','ZoneName'],
            'images'=>['DescribeImages',['Filters'=>[['Name'=>'image-type','Values'=>['PUBLIC_IMAGE']]],'Limit'=>100],['ImageSet'],'ImageId','ImageName'],
            'types'=>['DescribeZoneInstanceConfigInfos',['Filters'=>[['Name'=>'zone','Values'=>[$zone]]]],['InstanceTypeQuotaSet'],'InstanceType','InstanceTypeName'],
        ];
        [$operation,$params,$path,$id,$label] = $specs[$section] ?? throw new ApiError('选项类型无效');
        $service = 'ecs';
        $data = $this->rpc($account,$operation,($aliyun ? ['RegionId'=>$region] : [])+$params,$region,service:$service);
        foreach ($path as $key) $data=$data[$key] ?? [];
        if ($section === 'types') {
            $types = [];
            foreach ($data as $row) {
                $value = $row[$id];
                if (isset($types[$value])) continue;
                $cpu = (int)($row['CpuCoreCount'] ?? $row['Cpu'] ?? $row['CPU'] ?? 0);
                $memory = (float)($row['MemorySize'] ?? $row['Memory'] ?? 0);
                $family = $row['InstanceFamily'] ?? $row['InstanceTypeFamily'] ?? '';
                $types[$value] = [
                    'value'=>$value, 'cpu'=>$cpu, 'memory'=>$memory, 'family'=>$family,
                    'label'=>($cpu ? $cpu.' 核 / '.$memory.' GB · ' : '').($family ? $family.' · ' : '').$value,
                ];
            }
            $types = array_values($types);
            usort($types, fn ($a,$b)=>[$a['cpu'],$a['memory'],$a['value']] <=> [$b['cpu'],$b['memory'],$b['value']]);
            return $types;
        }
        return array_values(array_map(fn ($row)=>['value'=>$row[$id],'label'=>($row[$label] ?? $row[$id]).' · '.$row[$id], 'vpc'=>$row['VpcId'] ?? ''], $data));
    }

    public function renewInstance(array $account, string $region, string $id, int $months, bool $quote, string $token = ''): array
    {
        if (!in_array($months,[1,2,3,6,12],true)) throw new ApiError('续费时长无效');
        $ali=$account['provider']==='aliyun';
        if (!$ali && $account['provider']!=='tencent') throw new ApiError('此厂商暂不支持续费');
        $data=$this->rpc($account,'DescribeInstances',$ali ? ['RegionId'=>$region,'InstanceIds'=>json_encode([$id])] : ['InstanceIds'=>[$id]],$region);
        $row=$ali ? ($data['Instances']['Instance'][0] ?? []) : ($data['InstanceSet'][0] ?? []);
        if (($row['InstanceId'] ?? '')!==$id || ($row['InstanceChargeType'] ?? '')!==($ali ? 'PrePaid' : 'PREPAID')) throw new ApiError('只能续费当前账号地域内的包年包月实例');
        if ($ali) {
            $params=['RegionId'=>$region,'Period'=>$months===12 ? 1 : $months];
            if ($quote) $params+=['ResourceId'=>$id,'PriceUnit'=>$months===12 ? 'Year' : 'Month'];
            else $params+=['InstanceId'=>$id,'PeriodUnit'=>$months===12 ? 'Year' : 'Month','ClientToken'=>$token];
            $result=$this->rpc($account,$quote ? 'DescribeRenewalPrice' : 'RenewInstance',$params,$region,method:'POST');
        } else {
            $flag=$row['RenewFlag'] ?? '';
            if (!in_array($flag,['NOTIFY_AND_AUTO_RENEW','NOTIFY_AND_MANUAL_RENEW','DISABLE_NOTIFY_AND_MANUAL_RENEW'],true)) throw new ApiError('无法读取原续费标志，已停止操作');
            $result=$this->rpc($account,$quote ? 'InquiryPriceRenewInstances' : 'RenewInstances',['InstanceIds'=>[$id],'InstanceChargePrepaid'=>['Period'=>$months,'RenewFlag'=>$flag],'RenewPortableDataDisk'=>true],$region);
        }
        if (!$quote) return ['request_id'=>$result['RequestId'] ?? ''];
        if ($ali) { $price=$result['PriceInfo']['Price'] ?? []; $amount=$price['TradePrice'] ?? null; $currency=$price['Currency'] ?? ''; }
        else {
            $price=$result['Price'] ?? [];
            $amount=$price['OrderPrice']['DiscountPrice'] ?? $price['InstancePrice']['DiscountPrice'] ?? null;
            if (!isset($price['OrderPrice']['DiscountPrice']) && isset($price['BandwidthPrice']['DiscountPrice']) && $amount!==null) $amount+=(float)$price['BandwidthPrice']['DiscountPrice'];
            $currency=$price['InstancePrice']['Currency'] ?? (($account['site'] ?? 'china')==='international' ? 'USD' : 'CNY');
        }
        if ($amount===null || !is_numeric($amount) || (float)$amount<0 || $currency==='') throw new ApiError('云端未返回有效续费价格，已停止操作');
        return ['amount'=>(float)$amount,'currency'=>$currency,'months'=>$months,'expires'=>$row['ExpiredTime'] ?? $row['ExpireTime'] ?? null,'request_id'=>$result['RequestId'] ?? ''];
    }

    public function instanceBlueprint(array $account, string $region, string $id): array
    {
        $ali=$account['provider']==='aliyun';
        if (!$ali && $account['provider']!=='tencent') throw new ApiError('该厂商暂不支持新建同款');
        $data=$this->rpc($account,'DescribeInstances',$ali ? ['RegionId'=>$region,'InstanceIds'=>json_encode([$id])] : ['InstanceIds'=>[$id]],$region);
        $row=($ali ? ($data['Instances']['Instance'][0] ?? []) : ($data['InstanceSet'][0] ?? []));
        if (($row['InstanceId'] ?? '')!==$id) throw new ApiError('源实例不存在或无权限');
        $charge=$row['InstanceChargeType'] ?? '';
        if (!in_array($charge,$ali ? ['PrePaid','PostPaid'] : ['PREPAID','POSTPAID_BY_HOUR'],true) || !empty($row['SpotStrategy']) && $row['SpotStrategy']!=='NoSpot') throw new ApiError('竞价或特殊计费实例暂不支持新建同款');
        $disks=[];
        if ($ali) {
            $diskData=$this->rpc($account,'DescribeDisks',['RegionId'=>$region,'InstanceId'=>$id,'PageSize'=>100],$region);
            $all=$diskData['Disks']['Disk'] ?? [];
            if (($diskData['TotalCount'] ?? count($all))>count($all)) throw new ApiError('源实例磁盘过多，无法完整复制配置');
            $system=[];
            foreach ($all as $disk) {
                if (($disk['Type'] ?? '')==='system') $system=$disk;
                else $disks[]=$disk;
            }
        } else { $system=$row['SystemDisk'] ?? []; $disks=$row['DataDisks'] ?? []; }
        $normalize=function ($disk) use ($ali) {
            $type=$disk[$ali ? 'Category' : 'DiskType'] ?? '';
            $size=(int)($disk[$ali ? 'Size' : 'DiskSize'] ?? 0);
            if (!$size || !$type || !empty($disk['Encrypted']) || !empty($disk['Encrypt']) || !empty($disk['Shareable']) || str_starts_with(strtoupper($type),'LOCAL')) throw new ApiError('加密、共享、本地或信息不完整的磁盘暂不支持同款创建');
            return ['type'=>$type,'size'=>$size,'performance'=>$disk['PerformanceLevel'] ?? ''];
        };
        $system=$normalize($system);
        $network=$ali ? ($row['VpcAttributes'] ?? []) : ($row['VirtualPrivateCloud'] ?? []);
        $subnet=$network[$ali ? 'VSwitchId' : 'SubnetId'] ?? '';
        $groups=$ali ? ($row['SecurityGroupIds']['SecurityGroupId'] ?? []) : ($row['SecurityGroupIds'] ?? []);
        if (!$subnet || !$groups) throw new ApiError('源实例缺少 VPC 或安全组配置，暂不支持复制');
        $internet=$row['InternetAccessible'] ?? [];
        if (!empty($internet['BandwidthPackageId'])) throw new ApiError('共享带宽包实例暂不支持同款创建');
        $networkCharge=$ali ? ($row['InternetChargeType'] ?? '') : ($internet['InternetChargeType'] ?? '');
        $bandwidth=(int)($ali ? ($row['InternetMaxBandwidthOut'] ?? 0) : ($internet['InternetMaxBandwidthOut'] ?? 0));
        if ($bandwidth>0 && !in_array($networkCharge,$ali ? ['PayByTraffic','PayByBandwidth'] : ['TRAFFIC_POSTPAID_BY_HOUR','BANDWIDTH_POSTPAID_BY_HOUR','BANDWIDTH_PREPAID'],true)) throw new ApiError('该公网计费模式暂不支持复制');
        $image=$row['ImageId'] ?? '';
        $imageData=$this->rpc($account,'DescribeImages',$ali ? ['RegionId'=>$region,'ImageId'=>$image] : ['ImageIds'=>[$image]],$region);
        $imageRow=($ali ? ($imageData['Images']['Image'][0] ?? []) : ($imageData['ImageSet'][0] ?? []));
        if (($imageRow['ImageId'] ?? '')!==$image) throw new ApiError('原镜像已失效或无权限，请使用普通创建选择替代镜像');
        $result=['source_id'=>$id,'name'=>($row['InstanceName'] ?? 'server').'-copy','zone'=>$ali ? ($row['ZoneId'] ?? '') : ($row['Placement']['Zone'] ?? ''),
            'type'=>$row['InstanceType'] ?? '', 'image'=>$image,'image_label'=>$imageRow['ImageName'] ?? $image,
            'subnet'=>$subnet,'vpc'=>$network['VpcId'] ?? '', 'group'=>$groups[0],'groups'=>$groups,
            'disk'=>$system['size'],'system_disk'=>$system,'data_disks'=>array_map($normalize,$disks),
            'public_ip'=>$bandwidth>0 ? 'yes' : 'no','bandwidth'=>$bandwidth,
            'network_charge'=>in_array($networkCharge,['PayByTraffic','TRAFFIC_POSTPAID_BY_HOUR'],true) ? 'traffic' : 'bandwidth',
            'charge_type'=>in_array($charge,['PrePaid','PREPAID'],true) ? 'monthly' : 'hourly'];
        $result['checksum']=hash('sha256',json_encode($result,JSON_THROW_ON_ERROR));
        return $result;
    }

    public function provisionInstance(array $account, string $region, array $options, bool $quote = false): array
    {
        $public = ($options['public_ip'] ?? 'no') === 'yes';
        $bandwidth = $public ? (int)($options['bandwidth'] ?? 1) : 0;
        $traffic = ($options['network_charge'] ?? 'traffic') === 'traffic';
        $prepaid = ($options['charge_type'] ?? 'hourly') === 'monthly';
        $months = (int)($options['months'] ?? 1);
        if ($account['provider'] === 'aliyun') {
            $params = [
                'RegionId'=>$region,'ZoneId'=>$options['zone'],'InstanceType'=>$options['type'],
                'ImageId'=>$options['image'],'InstanceName'=>$options['name'],'VSwitchId'=>$options['subnet'],
                'SecurityGroupId'=>$options['group'],'InstanceChargeType'=>'PostPaid','Amount'=>1,
                'InternetMaxBandwidthOut'=>$bandwidth,'InternetChargeType'=>$traffic ? 'PayByTraffic' : 'PayByBandwidth',
                'Password'=>$options['password'],'ClientToken'=>$options['token'],
                'SystemDisk.Size'=>$options['disk'],
            ];
            if (!empty($options['clone'])) {
                $copy=$options['clone'];
                $params['SystemDisk.Category']=$copy['system_disk']['type'];
                if ($copy['system_disk']['performance']!=='') $params['SystemDisk.PerformanceLevel']=$copy['system_disk']['performance'];
                unset($params['SecurityGroupId']);
                foreach (array_values(array_unique(array_merge([$options['group']],$copy['groups']))) as $i=>$group) $params['SecurityGroupIds.'.($i+1)]=$group;
                foreach ($copy['data_disks'] as $i=>$disk) {
                    $params['DataDisk.'.($i+1).'.Size']=$disk['size'];
                    $params['DataDisk.'.($i+1).'.Category']=$disk['type'];
                    if ($disk['performance']!=='') $params['DataDisk.'.($i+1).'.PerformanceLevel']=$disk['performance'];
                }
            }
            if ($prepaid) $params = array_replace($params, ['InstanceChargeType'=>'PrePaid','Period'=>$months,'PeriodUnit'=>'Month','AutoRenew'=>!empty($options['auto_renew']) ? 'true' : 'false','AutoRenewPeriod'=>$months]);
            if ($quote) {
                unset($params['Password'],$params['ClientToken'],$params['InstanceChargeType'],$params['Amount'],$params['AutoRenew'],$params['AutoRenewPeriod']);
                $params = array_replace($params, ['ResourceType'=>'instance','PriceUnit'=>$prepaid ? 'Month' : 'Hour','Period'=>$prepaid ? $months : 1,'Amount'=>1,'ChargeType'=>$prepaid ? 'PrePaid' : 'PostPaid']);
            }
            return $this->rpc($account, $quote ? 'DescribePrice' : 'RunInstances', $params, $region, method:'POST');
        }
        if ($account['provider'] === 'tencent') {
            $params = [
                'Placement'=>['Zone'=>$options['zone']],'InstanceType'=>$options['type'],'ImageId'=>$options['image'],
                'InstanceName'=>$options['name'],'VirtualPrivateCloud'=>['VpcId'=>$options['vpc'],'SubnetId'=>$options['subnet']],
                'SecurityGroupIds'=>[$options['group']],'InstanceChargeType'=>'POSTPAID_BY_HOUR','InstanceCount'=>1,
                'LoginSettings'=>['Password'=>$options['password']],'ClientToken'=>$options['token'],
                'SystemDisk'=>['DiskSize'=>$options['disk']],
                'InternetAccessible'=>['PublicIpAssigned'=>$public,'InternetMaxBandwidthOut'=>$bandwidth,
                    'InternetChargeType'=>$traffic ? 'TRAFFIC_POSTPAID_BY_HOUR' : 'BANDWIDTH_POSTPAID_BY_HOUR'],
            ];
            if (!empty($options['clone'])) {
                $copy=$options['clone'];
                $params['SystemDisk']['DiskType']=$copy['system_disk']['type'];
                $params['SecurityGroupIds']=array_values(array_unique(array_merge([$options['group']],$copy['groups'])));
                if (!empty($copy['data_disks'])) $params['DataDisks']=array_map(fn ($disk)=>['DiskType'=>$disk['type'],'DiskSize'=>$disk['size']],$copy['data_disks']);
            }
            if ($prepaid) {
                $params['InstanceChargeType'] = 'PREPAID';
                $params['InstanceChargePrepaid'] = ['Period'=>$months,'RenewFlag'=>!empty($options['auto_renew']) ? 'NOTIFY_AND_AUTO_RENEW' : 'NOTIFY_AND_MANUAL_RENEW'];
                if (!$traffic) $params['InternetAccessible']['InternetChargeType'] = 'BANDWIDTH_PREPAID';
            }
            if ($quote) unset($params['LoginSettings'],$params['ClientToken']);
            return $this->rpc($account, $quote ? 'InquiryPriceRunInstances' : 'RunInstances', $params, $region);
        }
        throw new ApiError('此云厂商暂不支持创建服务器');
    }

    public function reinstallInstance(array $account, string $region, string $id, string $image, string $password): array
    {
        if ($account['provider'] === 'aliyun') {
            $data = $this->rpc($account, 'DescribeInstances', ['RegionId'=>$region,'InstanceIds'=>json_encode([$id], JSON_THROW_ON_ERROR)], $region);
            $instance = $data['Instances']['Instance'][0] ?? [];
            if (($instance['InstanceId'] ?? '') !== $id || ($instance['Status'] ?? '') !== 'Stopped') throw new ApiError('请先在当前地域停止该 ECS，再重装系统');
            return $this->rpc($account, 'ReplaceSystemDisk', ['RegionId'=>$region,'InstanceId'=>$id,'ImageId'=>$image,'Password'=>$password], $region, method:'POST');
        }
        if ($account['provider'] === 'tencent') {
            return $this->rpc($account, 'ResetInstance', ['InstanceId'=>$id,'ImageId'=>$image,'LoginSettings'=>['Password'=>$password]], $region);
        }
        throw new ApiError('此云厂商暂不支持重装系统');
    }
    public static function instanceState(string $status): array
    {
        $key=strtoupper($status);
        $labels=['RUNNING'=>'运行中','STOPPED'=>'已关机','PENDING'=>'创建中','STARTING'=>'开机中','STOPPING'=>'关机中','REBOOTING'=>'重启中','SHUTDOWN'=>'待销毁','TERMINATING'=>'销毁中','DELETED'=>'已释放','RECYCLING'=>'回收中','LAUNCH_FAILED'=>'创建失败','ENTER_RESCUE_MODE'=>'进入救援模式中','RESCUE_MODE'=>'救援模式','EXIT_RESCUE_MODE'=>'退出救援模式中','INITIALIZING'=>'初始化中'];
        return ['status_label'=>$labels[$key] ?? '未知状态','status_kind'=>$key==='RUNNING' ? 'good' : ($key==='LAUNCH_FAILED' ? 'bad' : ''),'allowed_actions'=>$key==='RUNNING' ? ['stop','reboot'] : ($key==='STOPPED' ? ['start'] : [])];
    }
    public function instanceDetail(array $account, string $region, string $id, string $project=''): array
    {
        $p=$account['provider'];
        $params=match($p) {
            'aliyun'=>['RegionId'=>$region,'InstanceIds'=>json_encode([$id])],
            'tencent'=>['InstanceIds'=>[$id]],
            'ucloud'=>array_filter(['Region'=>$region,'UHostIds.0'=>$id,'ProjectId'=>$project],fn($v)=>$v!==''),
            default=>throw new ApiError('此厂商不支持实例操作')
        };
        $data=$this->rpc($account,$p==='ucloud' ? 'DescribeUHostInstance' : 'DescribeInstances',$params,$region);
        foreach ($data['Instances']['Instance'] ?? $data['InstanceSet'] ?? $data['UHostSet'] ?? [] as $row) {
            if (($row['InstanceId'] ?? $row['UHostId'] ?? '')===$id) return $row;
        }
        throw new ApiError('当前账号和地域中未找到此实例，请刷新列表');
    }
    public function instanceAction(array $account, string $region, string $id, string $operation, string $project = ''): array
    {
        $actions = ['aliyun' => ['start' => 'StartInstance','stop' => 'StopInstance','reboot' => 'RebootInstance'],'tencent' => ['start' => 'StartInstances','stop' => 'StopInstances','reboot' => 'RebootInstances'],'ucloud' => ['start' => 'StartUHostInstance','stop' => 'StopUHostInstance','reboot' => 'RebootUHostInstance']];
        $action = $actions[$account['provider']][$operation] ?? throw new \RuntimeException('操作无效');
        $params = match($account['provider']) {
            'aliyun' => ['RegionId' => $region,'InstanceId' => $id],'tencent' => ['InstanceIds' => [$id]],default => array_filter(['Region' => $region,'UHostId' => $id,'ProjectId' => $project], fn ($v) => $v !== '')
        };
        $row=$this->instanceDetail($account,$region,$id,$project);
        $state=self::instanceState($row['Status'] ?? $row['InstanceState'] ?? $row['State'] ?? '');
        if (!in_array($operation,$state['allowed_actions'],true)) throw new ApiError('实例当前为'.$state['status_label'].'，不能执行此操作，请刷新列表');
        return $this->rpc($account, $action, $params, $region);
    }
    public function cloudflare(array $account, string $method, string $path, array $data = []): array
    {
        $keys = $this->credentials($account);
        $url = 'https://api.cloudflare.com/client/v4'.$path;
        $headers = ['Authorization' => 'Bearer '.preg_replace('/^(?:Bearer\s+)/i', '', trim($keys['token'] ?? ''))];
        if ($method === 'GET' && $data) {
            $url .= '?'.http_build_query($data, '', '&', PHP_QUERY_RFC3986);
        }
        $response = Http::json($method, $url, $headers, $method === 'GET' ? null : ($data ?: null));
        if (empty($response['success'])) {
            throw new \RuntimeException(Http::safeError(implode('；', array_column($response['errors'] ?? [], 'message')) ?: 'Cloudflare 请求失败'));
        }
        return $response;
    }
}
