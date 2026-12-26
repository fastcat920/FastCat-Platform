<?php
// Test-only. Loaded by the isolated launcher, never part of the embedded adapter.
declare(strict_types=1);

require_once getcwd().'/Cloud.php';
\CloudDesk\Http::$transport=static function(string $method,string $url,array $headers,string $body):array {
    static $files=[];
    $parsed=parse_url($url);
    $host=$parsed['host'];
    $path=$parsed['path']??'/';
    parse_str($parsed['query']??'',$params);
    $ok=static fn($data)=>['body'=>is_string($data)?$data:json_encode($data,JSON_THROW_ON_ERROR),'status'=>200,'headers'=>[]];
    if ($host==='api.telegram.org') {
        if ($method!=='POST' || !preg_match('~^/bot[0-9]+:[a-zA-Z0-9_-]+/(getMe|sendMessage)$~',$path)) throw new RuntimeException('invalid telegram request');
        if (str_ends_with($path,'/getMe')) return $ok(['ok'=>true,'result'=>['id'=>77,'username'=>'fastcat_test_bot','first_name'=>'FastCat']]);
        $data=json_decode($body,true,16,JSON_THROW_ON_ERROR);
        if (empty($data['chat_id']) || empty($data['text']) || empty($data['link_preview_options']['is_disabled'])) throw new RuntimeException('invalid telegram message');
        if (getenv('FCP_TEST_FAIL')==='1')return ['body'=>'{"ok":false,"error_code":429,"parameters":{"retry_after":90}}','status'=>429,'headers'=>[]];
        return $ok(['ok'=>true,'result'=>['message_id'=>12]]);
    }
    if ($host==='api.cloudflare.com') {
        if (($headers['Authorization']??'')!=='Bearer mock-cf') throw new RuntimeException('CF fixture authorization');
        if ($path==='/client/v4/user/tokens/verify')return ['body'=>json_encode(['message'=>'access token mock-cf expired']),'status'=>403,'headers'=>[]];
        if (str_contains($path,'/dns_records')) {
            return $ok(['success'=>true,'result'=>[['id'=>'record-1','type'=>'A','ttl'=>1,'proxied'=>true,'name'=>'edge.example.org','content'=>'192.0.2.12']]]);
        }
        return $ok(['success'=>true,'result'=>[['id'=>'zone-1','name'=>'example.org','status'=>'active','plan'=>['name'=>'Pro']]]]);
    }
    if (str_contains($host,'oss-') || $host==='oss.aliyuncs.com') {
        if (empty($headers['Authorization'])) throw new RuntimeException('missing OSS authorization');
        if ($method==='PUT') {
            if($path==='/fail-once.json' && getenv('FCP_TEST_FAIL')==='1')throw new RuntimeException('fixture failure');
            if($path==='/sample.bin' && $body!==str_repeat('Z',600000)) throw new RuntimeException('upload byte mismatch');
            $files[$path]=$body;
            return $ok('');
        }
        if($path==='/sample.bin')return $ok("fixture\x00object");
        if(isset($files[$path])) return $ok($files[$path]);
        if(str_starts_with($host,'bucket-one.'))return $ok('<ListBucketResult><Contents><Key>sample.bin</Key><Size>16</Size><LastModified>2026-12-18T12:00:00Z</LastModified></Contents></ListBucketResult>');
        return $ok('<ListAllMyBucketsResult><Buckets><Bucket><Name>bucket-one</Name><Location>oss-cn-hangzhou</Location><CreationDate>2026-12-18</CreationDate></Bucket></Buckets></ListAllMyBucketsResult>');
    }
    if(!isset($params['Action']))parse_str($body,$params);
    if (($params['AccessKeyId']??'')!=='mock-id'||empty($params['Signature']))throw new RuntimeException('missing provider authorization');
    return $ok(match($params['Action']??''){
        'DescribeRegions'=>['Regions'=>['Region'=>[['RegionId'=>'cn-hangzhou','LocalName'=>'杭州']]]],
        'DescribeInstances'=>['Instances'=>['Instance'=>[['InstanceId'=>'i-test','InstanceName'=>'杭州入口','ZoneId'=>'cn-hangzhou-a','Cpu'=>2,'Memory'=>4096,'PublicIpAddress'=>['IpAddress'=>['192.0.2.8']],'Status'=>getenv('FCP_TEST_FAIL')==='1'?'Stopped':'Running','InstanceChargeType'=>'PostPaid']]],'TotalCount'=>1],
        'DescribeDomains'=>['Domains'=>['Domain'=>[['DomainName'=>'example.net']]],'TotalCount'=>1],
        'DescribeDomainInfo'=>['MinTtl'=>60],
        'DescribeDomainRecords'=>['DomainRecords'=>['Record'=>[['RecordId'=>'test-record','RR'=>'edge','Type'=>'A','Value'=>'192.0.2.13','TTL'=>600]]],'TotalCount'=>1],
        'ListCloudGtmMonitorNodes'=>['MonitorNodes'=>['MonitorNode'=>[]]],
        'DescribeCloudGtmSystemLines'=>['SystemLines'=>['SystemLine'=>[]]],
        'DescribeCloudGtmAddressPool'=>['AddressPoolId'=>'pool-fixture','AddressPoolName'=>'杭州地址池'],
        'DescribeCloudGtmAddress'=>['AddressId'=>'address-fixture','Address'=>'192.0.2.15','HealthStatus'=>getenv('FCP_TEST_FAIL')==='1'?'exceptional':'ok'],
        'DescribeCloudGtmMonitorTemplate'=>['TemplateId'=>'template-fixture','Name'=>'连通性测试'],
        'ListCloudGtmInstances'=>['Instances'=>['Instance'=>[['InstanceId'=>'gtm-lab']]],'TotalItems'=>1],
        'DescribeCloudGtmInstanceConfigFullInfo'=>['InstanceId'=>'gtm-lab','ConfigId'=>'cfg-lab','ScheduleDomainName'=>'gtm.example.net','EnableStatus'=>'enable'],
        'ListCloudGtmInstanceConfigs'=>['InstanceConfigs'=>['InstanceConfig'=>[['ScheduleDomainName'=>'gtm.example.net','ConfigId'=>'cfg-lab','InstanceId'=>'gtm-lab','EnableStatus'=>'enable']]],'TotalItems'=>1],
        'ListCloudGtmAddressPools'=>['AddressPools'=>['AddressPool'=>[['AddressPoolId'=>'pool-fixture','AddressPoolName'=>'杭州地址池']]],'TotalItems'=>1],
        'ListCloudGtmAddresses'=>['Addresses'=>['Address'=>[['AddressId'=>'address-fixture','Address'=>'192.0.2.15','HealthStatus'=>getenv('FCP_TEST_FAIL')==='1'?'exceptional':'ok']]],'TotalItems'=>1],
        'ListCloudGtmMonitorTemplates'=>['Templates'=>['Template'=>[['TemplateId'=>'template-fixture','Name'=>'连通性测试']]],'TotalItems'=>1],
        'CreateCloudGtmAddressPool'=>getenv('FCP_TEST_FAIL')==='1'?throw new RuntimeException('test reply missing'):['AddressPoolId'=>'pool-fixture','RequestId'=>'gtm-fixture'],
        'UpdateDomainRecord'=>['RecordId'=>'test-record','RequestId'=>'req-lab'],
        'RebootInstance'=>['RequestId'=>'req-reboot'],
        default=>throw new RuntimeException('unhandled fixture operation')
    });
};