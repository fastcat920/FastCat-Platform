<?php

declare(strict_types=1);
namespace CloudDesk;

/** IPv4 network inventory and resumable, single-resource-at-a-time provisioning. */
final class Networks
{
    public function __construct(private Cloud $cloud, private ?Store $store = null) {}

    public function catalog(array $account, string $region, ?string $only = null): array
    {
        $ali = $account['provider'] === 'aliyun';
        if (!$ali && $account['provider'] !== 'tencent') throw new ApiError('此厂商暂不支持网络管理');
        $result = ['vpcs'=>[], 'subnets'=>[]];
        foreach ($only ? [$only] : ['vpcs','subnets'] as $kind) {
            for ($page=1; $page<=100; ++$page) {
                $params = $ali ? ['RegionId'=>$region,'PageNumber'=>$page,'PageSize'=>50] : ['Offset'=>(string)(($page-1)*100),'Limit'=>'100'];
                $operation = $kind==='vpcs' ? 'DescribeVpcs' : ($ali ? 'DescribeVSwitches' : 'DescribeSubnets');
                $data = $this->cloud->rpc($account,$operation,$params,$region,service:'vpc');
                $rows = $ali ? ($kind==='vpcs' ? ($data['Vpcs']['Vpc'] ?? null) : ($data['VSwitches']['VSwitch'] ?? null)) : ($data[$kind==='vpcs' ? 'VpcSet' : 'SubnetSet'] ?? null);
                if (!is_array($rows) || !isset($data['TotalCount']) || !is_numeric($data['TotalCount'])) throw new ApiError('网络查询结果不完整，请检查权限后重试');
                foreach ($rows as $row) {
                    $id = $row[$kind==='vpcs' ? 'VpcId' : ($ali ? 'VSwitchId' : 'SubnetId')] ?? '';
                    if (!$id) throw new ApiError('网络查询缺少资源标识');
                    $name = $row[$kind==='vpcs' ? 'VpcName' : ($ali ? 'VSwitchName' : 'SubnetName')] ?? '';
                    $result[$kind][] = ['value'=>$id,'name'=>$name,'label'=>($name ?: $id).' · '.($row['CidrBlock'] ?? ''),'cidr'=>$row['CidrBlock'] ?? '',
                        'vpc'=>$kind==='vpcs' ? $id : ($row['VpcId'] ?? ''),'zone'=>$row[$ali ? 'ZoneId' : 'Zone'] ?? '',
                        'available'=>!$ali || ($row['Status'] ?? '')==='Available',
                        'free_ips'=>$row['AvailableIpAddressCount'] ?? null];
                }
                if (count($result[$kind]) >= (int)$data['TotalCount']) break;
                if (!$rows || $page===100) throw new ApiError('网络列表未完整返回，请稍后重试');
            }
        }
        return $result;
    }

    public static function cidr(string $value): array
    {
        if (!preg_match('/^([0-9.]+)\/(\d{1,2})$/D',$value,$m) || !filter_var($m[1],FILTER_VALIDATE_IP,FILTER_FLAG_IPV4) || (int)$m[2]>32) throw new ApiError('请输入有效的 IPv4 CIDR 网段');
        $prefix=(int)$m[2]; $start=(int)sprintf('%u',ip2long($m[1])); $size=2 ** (32-$prefix);
        if ($start % $size !== 0) throw new ApiError('网段必须填写网络地址，例如 10.0.0.0/24');
        return [$start,$start+$size-1,$prefix];
    }
    public static function contains(string $parent, string $child): bool
    {
        [$a,$b]=self::cidr($parent); [$c,$d]=self::cidr($child);
        return $a<=$c && $b>=$d;
    }
    public static function overlaps(string $a, string $b): bool
    {
        [$a0,$a1]=self::cidr($a); [$b0,$b1]=self::cidr($b);
        return $a0<=$b1 && $b0<=$a1;
    }
    private function privateCidr(string $cidr, bool $subnet, bool $ali): void
    {
        [,,$prefix]=self::cidr($cidr);
        $private=false;
        foreach (['10.0.0.0/8','172.16.0.0/12','192.168.0.0/16'] as $range) if (self::contains($range,$cidr)) $private=true;
        if (!$private || $prefix<($subnet ? 16 : ($ali ? 8 : 12)) || $prefix>($subnet && $ali ? 29 : 28)) throw new ApiError('请输入厂商支持的私网 IPv4 网段和掩码');
    }
    private function jobs(): array { return $this->store?->read()['network_jobs'] ?? []; }
    private function save(string $key, array $job): void
    {
        $this->store->transaction(function(array &$s) use ($key,$job) {
            if ($job['phase']==='done' && ($s['network_jobs'][$key]['phase'] ?? '')!=='done') Store::event($s,'network.create',$job['subnet_id']);
            $s['network_jobs'][$key]=$job;
        });
    }
    public function pending(array $account, string $region): array
    {
        $items=[];
        foreach ($this->jobs() as $job) if ($job['account']===$account['id'] && $job['region']===$region && $job['phase']!=='done') {
            $items[]=$this->receipt($job)+['input'=>$job['input'],'token'=>$job['token']];
        }
        return array_slice($items,-20);
    }
    private function receipt(array $job): array
    {
        return array_intersect_key($job,array_flip(['phase','vpc_id','subnet_id','vpc_name','subnet_name','error']));
    }
    private function find(array $rows, string $id, string $name, string $cidr): ?array
    {
        $matches=array_values(array_filter($rows,fn ($r)=>($id!=='' ? $r['value']===$id : $r['name']===$name) && $r['cidr']===$cidr));
        if (count($matches)>1) throw new ApiError('存在多个同名网络资源，请在云控制台核对后继续');
        return $matches[0] ?? null;
    }
    private function definiteFailure(\RuntimeException $error): bool
    {
        $code=$error instanceof CloudResponseError ? $error->providerCode : $error->getMessage();
        return preg_match('/^(?:Invalid|Missing|AuthFailure|Unauthorized|Forbidden|OperationDenied|Quota|LimitExceeded|Conflict|ResourceNotFound)/',$code)===1;
    }

    public function create(array $account, string $region, array $input, string $token): array
    {
        if (!$this->store || !preg_match('/^(?:[a-f0-9]{32}|[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12})$/D',$token)) throw new ApiError('网络操作标识无效');
        $ali=$account['provider']==='aliyun';
        if (!$ali && $account['provider']!=='tencent') throw new ApiError('此厂商暂不支持网络管理');
        $key=hash('sha256',$account['id'].'|'.$region.'|'.$token);
        $lock=Store::lock('network-'.$key,'该网络正在创建，请稍后刷新');
        try {
            $job=$this->jobs()[$key] ?? null;
            $fingerprint=hash('sha256',json_encode($input,JSON_THROW_ON_ERROR));
            $credentials=hash('sha256',json_encode($account['credentials'],JSON_THROW_ON_ERROR));
            if ($job && ($job['fingerprint']!==$fingerprint || $job['credentials']!==$credentials)) throw new ApiError('操作参数或凭证已变化，请恢复原参数或新建其他网络');
            if ($job && $job['phase']==='done') return $this->receipt($job);
            $catalog=$this->catalog($account,$region);
            if (!$job) {
                if (!in_array($input['mode'],['new','existing'],true)) throw new ApiError('网络创建方式无效');
                foreach (['subnet_name',...($input['mode']==='new' ? ['vpc_name'] : [])] as $field) {
                    if ($input[$field]==='' || strlen($input[$field])>40 || preg_match('/[\x00-\x1f]/',$input[$field])) throw new ApiError('网络名称不能为空，且最多 40 字节');
                }
                $zones=$this->cloud->serverOptions($account,$region,'zones','');
                if (!in_array($input['zone'],array_column($zones,'value'),true)) throw new ApiError('请选择当前地域的有效可用区');
                $this->privateCidr($input['subnet_cidr'],true,$ali);
                if ($input['mode']==='new') { $this->privateCidr($input['vpc_cidr'],false,$ali); $parent=$input['vpc_cidr']; }
                else {
                    $vpc=array_values(array_filter($catalog['vpcs'],fn ($v)=>$v['value']===$input['vpc_id'] && $v['available']))[0] ?? null;
                    if (!$vpc) throw new ApiError('所选 VPC 不存在或尚未可用');
                    $parent=$vpc['cidr'];
                }
                if (!self::contains($parent,$input['subnet_cidr'])) throw new ApiError('子网网段必须位于所选 VPC 网段内');
                foreach ($catalog['subnets'] as $subnet) if ($input['mode']==='existing' && $subnet['vpc']===$input['vpc_id'] && self::overlaps($subnet['cidr'],$input['subnet_cidr'])) throw new ApiError('子网网段与已有子网重叠，请更换网段');
                $suffix='-'.substr(str_replace('-','',$token),0,10);
                $job=['account'=>$account['id'],'region'=>$region,'credentials'=>$credentials,'fingerprint'=>$fingerprint,'token'=>$token,'input'=>$input,
                    'phase'=>$input['mode']==='new' ? 'create_vpc' : 'wait_vpc','vpc_id'=>$input['mode']==='existing' ? $input['vpc_id'] : '',
                    'subnet_id'=>'','vpc_name'=>$input['mode']==='new' ? $input['vpc_name'].$suffix : ($vpc['name'] ?: $vpc['value']),
                    'subnet_name'=>$input['subnet_name'].$suffix,'parent_cidr'=>$parent,'error'=>''];
                $this->save($key,$job);
            }
            $job['error']='';
            // A crash/timeout after sending a create must be reconciled, never blindly reissued.
            if (in_array($job['phase'],['sending_vpc','uncertain_vpc'],true)) {
                $found=$this->find($catalog['vpcs'],$job['vpc_id'],$job['vpc_name'],$job['parent_cidr']);
                if (!$found) { $job['error']='VPC 创建结果尚未确认，请稍后重试或在云控制台核对；系统不会重复创建'; return $this->finish($key,$job); }
                $job['vpc_id']=$found['value']; $job['phase']='wait_vpc';
            }
            if ($job['phase']==='create_vpc') {
                $job['phase']='sending_vpc';$this->save($key,$job);
                try {
                    $params=$ali ? ['RegionId'=>$region,'VpcName'=>$job['vpc_name'],'CidrBlock'=>$job['parent_cidr'],'ClientToken'=>$token] : ['VpcName'=>$job['vpc_name'],'CidrBlock'=>$job['parent_cidr']];
                    $data=$this->cloud->rpc($account,'CreateVpc',$params,$region,service:'vpc',method:'POST');
                    $job['vpc_id']=$ali ? ($data['VpcId'] ?? '') : ($data['Vpc']['VpcId'] ?? '');
                    if (!$job['vpc_id']) throw new \RuntimeException('云端未返回 VPC 标识');
                    $job['phase']='wait_vpc';
                } catch (\RuntimeException $error) { $job['phase']=$this->definiteFailure($error) ? 'create_vpc' : 'uncertain_vpc';$job['error']=$error->getMessage(); }
                return $this->finish($key,$job);
            }
            $vpc=$this->find($catalog['vpcs'],$job['vpc_id'],$job['vpc_name'],$job['parent_cidr']);
            if (!$vpc || !$vpc['available']) { $job['error']='等待 VPC 就绪，已创建的资源会保留';return $this->finish($key,$job); }
            if (in_array($job['phase'],['sending_subnet','uncertain_subnet','wait_subnet'],true)) {
                $found=$this->find($catalog['subnets'],$job['subnet_id'],$job['subnet_name'],$input['subnet_cidr']);
                if ($found && $found['vpc']===$job['vpc_id'] && $found['zone']===$input['zone']) {
                    $job['subnet_id']=$found['value'];$job['phase']=$found['available'] ? 'done' : 'wait_subnet';
                } else $job['error']='子网创建结果尚未确认，请稍后刷新；已创建的 VPC 会保留，不会重复创建';
                return $this->finish($key,$job);
            }
            foreach ($catalog['subnets'] as $subnet) if ($subnet['vpc']===$job['vpc_id'] && self::overlaps($subnet['cidr'],$input['subnet_cidr'])) {
                $job['error']='子网网段与现有子网重叠，请在云控制台核对。已创建的 VPC 会保留';
                return $this->finish($key,$job);
            }
            $job['phase']='sending_subnet';$this->save($key,$job);
            try {
                $params=$ali ? ['RegionId'=>$region,'VpcId'=>$job['vpc_id'],'ZoneId'=>$input['zone'],'VSwitchName'=>$job['subnet_name'],'CidrBlock'=>$input['subnet_cidr'],'ClientToken'=>hash('sha256',$token.'-subnet')] : ['VpcId'=>$job['vpc_id'],'Zone'=>$input['zone'],'SubnetName'=>$job['subnet_name'],'CidrBlock'=>$input['subnet_cidr']];
                $data=$this->cloud->rpc($account,$ali ? 'CreateVSwitch' : 'CreateSubnet',$params,$region,service:'vpc',method:'POST');
                $job['subnet_id']=$ali ? ($data['VSwitchId'] ?? '') : ($data['Subnet']['SubnetId'] ?? '');
                if (!$job['subnet_id']) throw new \RuntimeException('云端未返回子网标识');
                $job['phase']='wait_subnet';
            } catch (\RuntimeException $error) { $job['phase']=$this->definiteFailure($error) ? 'create_subnet' : 'uncertain_subnet';$job['error']=$error->getMessage(); }
            return $this->finish($key,$job);
        } finally { Store::unlock($lock); }
    }
    private function finish(string $key, array $job): array { $this->save($key,$job);return $this->receipt($job); }

    public function validateSelection(array $account, string $region, array $options): void
    {
        $catalog=$this->catalog($account,$region);
        $subnet=array_values(array_filter($catalog['subnets'],fn ($s)=>$s['value']===$options['subnet'] && $s['zone']===$options['zone'] && $s['available']))[0] ?? null;
        if (!$subnet || ($subnet['free_ips']!==null && (int)$subnet['free_ips']<1)) throw new ApiError('所选子网不在当前可用区、尚未可用或没有剩余 IP，请刷新网络');
        if ($options['vpc']!==$subnet['vpc']) throw new ApiError('VPC 与子网不匹配，请刷新网络');
        if (!array_filter($catalog['vpcs'],fn ($v)=>$v['value']===$subnet['vpc'] && $v['available'])) throw new ApiError('所选 VPC 不存在或尚未就绪，请刷新网络');
        if ($account['provider']==='aliyun') {
            $wanted=array_unique(array_merge([$options['group']],$options['clone']['groups'] ?? []));$groups=$this->cloud->serverOptions($account,$region,'groups','');
            foreach ($wanted as $id) {
                $group=array_values(array_filter($groups,fn ($g)=>$g['value']===$id))[0] ?? null;
                if (!$group || $group['vpc']!==$subnet['vpc']) throw new ApiError('安全组与所选 VPC 不匹配，请重新选择安全组');
            }
        }
    }
}
