<?php

declare(strict_types=1);

namespace CloudDesk;

final class ApiError extends \RuntimeException
{
    public function __construct(string $message, public int $status = 422)
    {
        parent::__construct($message);
    }
}
final class Api
{
    private Store $store;
    private Security $security;
    private Cloud $cloud;
    private Objects $objects;
    private Configs $configs;
    private array $input;
    public function __construct(string $key, array $input, private string $actor)
    {
        $this->input = $input;
        $this->store = new Store();
        $this->security = new Security($key);
        $this->cloud = new Cloud($this->security);
        $this->objects = new Objects($this->cloud);
        $this->configs = new Configs($this->security);
    }
    private function text(string $key, int $max = 1024, bool $required = true, bool $trim = true): string
    {
        $value = $this->input[$key] ?? '';
        if (!is_scalar($value)) {
            throw new ApiError('字段格式错误：'.$key);
        }
        $value = ($trim && !in_array($key, ['password','old'], true)) ? trim((string)$value) : (string)$value;
        if (($required && $value === '') || strlen($value) > $max) {
            throw new ApiError('请检查字段：'.$key);
        }
        return $value;
    }
    private function id(string $key = 'id'): int
    {
        $id = filter_var($this->input[$key] ?? null, FILTER_VALIDATE_INT, ['options' => ['min_range' => 1]]);
        if (!$id) {
            throw new ApiError('记录 ID 无效');
        }
        return $id;
    }
    private function account(): array
    {
        $a = Store::find($this->store->read(), 'accounts', $this->id('account_id'));
        if (!$a['enabled']) {
            throw new ApiError('账号已停用');
        }
        return $a;
    }
    private function region(): string
    {
        $region = $this->text('region', 50);
        if (!preg_match('/^[a-z0-9-]+$/', $region)) {
            throw new ApiError('地域 ID 无效');
        }
        return $region;
    }
    private function confirmation(): void
    {
        if (!in_array($this->input['confirmed'] ?? null,[true,'true'],true)) {
            throw new ApiError('请点击确认按钮后提交');
        }
    }
    private function record(string $action, string $resource, string $status = 'success'): void
    {
        $this->store->transaction(fn (array &$s) => Store::event($s, $action, $resource, $status));
    }
    private function limited(string $scope, int $limit, int $seconds): void
    {
        $key = hash('sha256', $scope.'|'.$this->actor);
        $allowed = $this->store->transaction(function (array &$s) use ($key, $limit, $seconds) {
            $now = time();
            $s['rates'] = array_filter($s['rates'], fn ($r) => $r['until'] > $now);
            $r = $s['rates'][$key] ?? ['count' => 0,'until' => $now + $seconds];
            $r['count']++;
            $s['rates'][$key] = $r;
            return $r['count'] <= $limit;
        });
        if (!$allowed) {
            throw new ApiError('请求过于频繁，请稍后重试', 429);
        }
    }
    // Check only the API chosen for the credential. Do not return a
    // provider body or persist a submitted credential on failure.
    private function probe(array $account): array
    {
        $mode=$this->text('check',32,false) ?: ($account['provider']==='cloudflare' ? 'zones' : 'regions');
        $provider=$account['provider'];
        $allowed=match($provider) {
            'cloudflare'=>['zones'],
            'aliyun'=>['regions','storage','dns','gtm','billing'],
            default=>['regions','storage','billing']
        };
        if (!in_array($mode,$allowed,true)) throw new ApiError('请选择该厂商支持的校验方式');
        $region=$mode==='storage' ? $this->region() : '';
        $this->limited('account.verify',30,60);
        try {
            match ($mode) {
                'regions'=>$this->cloud->regions($account),
                'storage'=>$this->objects->buckets($account,$region),
                'gtm'=>(new Gtm($this->cloud,$this->store,$this->security))->listing($account,'list'),
                'billing'=>$this->cloud->billing($account),
                'dns'=>$this->cloud->rpc($account,'DescribeDomains',['PageNumber'=>1,'PageSize'=>20],service:'alidns'),
                'zones'=>$this->cloud->cloudflare($account,'GET','/zones',['per_page'=>5,'page'=>1]),
            };
            return ['at'=>time(),'check'=>$mode,'ok'=>true];
        } catch (\RuntimeException $error) {
            $message=$error->getMessage();
            $reason=match(true) {
                (bool)preg_match('/timeout|timed out|超时|连接失败/i',$message)=>'连接云接口超时或失败',
                (bool)preg_match('/(?:denied|forbidden|unauthori|signature|token|权限|认证|签名|凭证|403|401)/i',$message)=>'访问凭证或所选接口权限校验失败',
                default=>'云端未返回有效的校验结果'
            };
            return ['at'=>time(),'check'=>$mode,'ok'=>false,'reason'=>$reason];
        }
    }

    private function objectImpact(array $account, string $region, string $bucket, string $key): array
    {
        $s=$this->store->read();
        $refs=[];
        $providers=array_column($s['accounts'],'provider','id');
        foreach ($s['targets'] as $target) {
            if ([$providers[$target['account_id']] ?? '',$target['region'],$target['bucket'],$target['key']]!==[$account['provider'],$region,$bucket,$key]) continue;
            $plans=[];
            foreach ($s['plans'] as $plan) {
                if (in_array($target['id'],$plan['targets'] ?? [],true)) $plans[]=$plan['name'];
            }
            $refs[]=['id'=>$target['id'],'name'=>$target['name'],'plans'=>$plans];
        }
        $destination=hash('sha256',json_encode([$account['provider'],$region,$bucket,$key]));
        $latest=null;
        foreach ($s['publications'] as $job) {
            if (($job['destination'] ?? '')!==$destination || $job['status']!=='success' || $job['id']<=($latest['id'] ?? 0)) continue;
            $latest=array_intersect_key($job,array_flip(['id','version_id','checksum','started_at','target_name']));
        }
        $snapshot=['references'=>$refs,'published'=>$latest];
        return $snapshot+['review'=>hash('sha256',json_encode([$account['id'],$account['revision'] ?? 0,$destination,$snapshot],JSON_THROW_ON_ERROR))];
    }

    private function reviewObject(array $account, string $bucket, string $key): void
    {
        $impact=$this->objectImpact($account,$this->region(),$bucket,$key);
        $token=$this->text('review',64,false);
        if (($token!=='' || $impact['references'] || $impact['published']) && !hash_equals($impact['review'],$token)) {
            throw new ApiError('配置分发引用或文件版本有变化，请刷新后重新核对',409);
        }
    }

    // A successful mutation does not imply a matching record or public DNS
    // propagation. Only compare the returned record ID, never retry a write.
    private function dnsReceipt(array $a,string $action,string $id,array $result,array $expected): array
    {
        $cf=str_starts_with($action,'cf.');
        $remove=str_ends_with($action,'.delete');
        $result['fcp_verification']='verify';
        if (!$id) $id=(string)($cf ? ($result['result']['id'] ?? '') : ($result['RecordId'] ?? ''));
        if ($id==='') return $result;
        $result['fcp_record_id']=$id;
        try {
            $page=max(1,(int)($this->input['page'] ?? 1));
            if ($cf) {
                $path='/zones/'.rawurlencode($this->text('zone',100)).'/dns_records';
                $reply=$this->cloud->cloudflare($a,'GET',$path,['page'=>$page,'per_page'=>50]);
                $items=$reply['result'] ?? null;
                $total=$reply['result_info']['total_count'] ?? null;
            } else {
                $domain=$this->text('domain',253,false);
                if ($domain==='') return $result;
                $reply=$this->cloud->rpc($a,'DescribeDomainRecords',['DomainName'=>$domain,'PageNumber'=>$page,'PageSize'=>50],service:'alidns');
                $items=$reply['DomainRecords']['Record'] ?? null;
                $total=$reply['TotalCount'] ?? null;
            }
            if (!is_array($items) || !array_is_list($items)) return $result;
            foreach ($items as $row) {
                if (!is_array($row) || !isset($row[$cf?'id':'RecordId'])) return $result;
                if ((string)$row[$cf?'id':'RecordId']!==$id) continue;
                if ($remove) return $result;
                if ($cf) {
                    foreach (['name','type','ttl','proxied'] as $key) if (!array_key_exists($key,$expected)) return $result;
                    if (!isset($expected['content']) && !isset($expected['data'])) return $result;
                }
                foreach ($expected as $key=>$value) {
                    if ($key==='RecordId' || $key==='DomainName') continue;
                    if (!array_key_exists($key,$row)) return $result;
                    if (in_array($key,['TTL','ttl','priority','Priority'],true) && is_numeric($value) && is_numeric($row[$key]) && (int)$value===(int)$row[$key]) continue;
                    if ($row[$key]!==$value) return $result;
                }
                $result['fcp_verification']='confirmed';
                return $result;
            }
            if ($remove && $page===1 && is_numeric($total) && (int)$total===count($items)) $result['fcp_verification']='confirmed';
        } catch (\Throwable) {
            // Preserve the successful write receipt on a read timeout.
        }
        return $result;
    }
    private function safe(array $state): array
    {
        // Only project fields that the resource console needs.
        $state = array_intersect_key($state,array_flip(['accounts','targets','versions','publications','settings','plans','templates','events']));
        foreach ($state['versions'] as &$v) $v['edit_token'] = Checks::token($v);
        unset($v);
        foreach ($state['publications'] as &$p) unset($p['frozen']);
        unset($p);
        foreach ($state['accounts'] as &$a) {
            $a['has_credentials'] = !empty($a['credentials']);
            unset($a['credentials']);
            $a['references'] = array_values(array_map(fn ($t) => $t['name'], array_filter($state['targets'], fn ($t) => (int)$t['account_id'] === (int)$a['id'])));
        }
        unset($a);
        $state['settings']['has_xor_key'] = !empty($state['settings']['xor_key']);
        unset($state['settings']['xor_key'],$state['settings']['signing_secret']);
        $state['events'] = array_reverse($state['events']);
        return $state;
    }
    public function dispatch(string $action): mixed
    {
        $exclusive = in_array($action,['system.discovery','target.save','target.delete','plan.save','object.upload','object.delete','account.save','account.delete','config.settings','config.signing.import','template.delete'],true) ? (new Releases($this->store,$this->security,$this->objects,$this->configs))->lock() : null;
        try {
        switch ($action) {
            case 'ssl.list':case 'ssl.add':case 'ssl.edit':case 'ssl.check':case 'ssl.remove':
                $ssl=new Certificates($this->store,new Notifications($this->store,$this->security));
                if ($action==='ssl.list') return $ssl->listing();
                if ($action==='ssl.remove') return $ssl->remove($this->id());
                $this->limited('ssl.probe',15,60);
                if ($action==='ssl.add') return $ssl->add($this->text('domain',253), (int)($this->input['channel_id'] ?? 0));
                if ($action==='ssl.edit') return $ssl->add($this->text('domain',253), (int)($this->input['channel_id'] ?? 0), $this->id());
                return $ssl->check($this->id());

            case 'ssl.tick':
                $notifications = new Notifications($this->store, $this->security);
                $checked = (new Certificates($this->store,$notifications))->run();
                return ['checked'=>$checked,'sent'=>$notifications->process(2)];
            case 'notify.center':return (new Notifications($this->store,$this->security))->listing(true);
            case 'notify.detail':return (new Notifications($this->store,$this->security))->detail($this->id());
            case 'notify.source.save':return (new Notifications($this->store,$this->security))->saveSource($this->input);
            case 'notify.source.delete':$this->confirmation();return (new Notifications($this->store,$this->security))->remove('source',$this->id());
            case 'notify.source.rotate':$this->confirmation();return (new Notifications($this->store,$this->security))->rotate($this->id());
            case 'notify.source.access':return (new Notifications($this->store,$this->security))->access($this->id());
            case 'notify.process':return (new Notifications($this->store,$this->security))->process(5);
            case 'notify.webhook':
                $body=$this->input['body'];
                if ($this->input['json']) $payload=json_decode($body,true,16,JSON_THROW_ON_ERROR);
                else parse_str($body,$payload);
                if (!is_array($payload)) throw new ApiError('回调内容格式不正确');
                return (new Notifications($this->store,$this->security))->receive($this->id(),$this->input['key'],$payload,$this->input['json']?$body:null);
            case 'notify.list':return (new Notifications($this->store,$this->security))->listing();
            case 'notify.channel.save':return (new Notifications($this->store,$this->security))->saveChannel($this->input);
            case 'notify.channel.delete':$this->confirmation();return (new Notifications($this->store,$this->security))->remove('channel',$this->id());
            case 'notify.verify':$this->limited('notify.verify',10,60);return (new Notifications($this->store,$this->security))->verify($this->id());
            case 'notify.test':$this->limited('notify.test',10,60);return (new Notifications($this->store,$this->security))->test($this->id());
            case 'notify.retry':$this->limited('notify.retry',10,60);return (new Notifications($this->store,$this->security))->retry($this->id());
            case 'overview':Plans::migrate($this->store);
                (new Releases($this->store,$this->security,$this->objects,$this->configs))->recover();
                return $this->safe($this->store->read());
            case 'account.verify':
                $account=$this->account();
                $probe=$this->probe($account);
                $this->store->transaction(function(array &$s) use ($account,$probe) {
                    $row=Store::find($s,'accounts',$account['id']);
                    if ($row['credentials']!==$account['credentials'] || ($row['revision'] ?? 0)!==($account['revision'] ?? 0)) throw new ApiError('云账号已变化，请先刷新',409);
                    $row['probe']=$probe;
                    Store::put($s,'accounts',$row);
                    Store::event($s,'account.verify',$row['name'],$probe['ok']?'success':'failed');
                });
                return $probe;
            case 'account.save':
                $name = $this->text('name', 100);
                $note = $this->text('note',8000,false);
                if (preg_match_all('/[\s\S]/u',$note) > 2000) throw new ApiError('备注最多 2000 字');
                $provider = $this->text('provider', 20);
                if (!in_array($provider, ['aliyun','tencent','ucloud','cloudflare'], true)) {
                    throw new ApiError('云厂商无效');
                }
                $id = (int)($this->input['id'] ?? 0);
                $site = $this->text('site', 20, false) ?: 'china';
                if (!in_array($site, ['china','international'], true)) {
                    throw new ApiError('站点无效');
                }
                $s=$this->store->read();
                $existing=$id ? Store::find($s,'accounts',$id) : null;
                if ($id && isset($this->input['revision']) && (int)$this->input['revision']!==($existing['revision'] ?? 0)) throw new ApiError('云账号已变化，请先刷新',409);
                $row=$existing ?? ['id'=>0,'credentials'=>[]];
                if ($id && $row['provider'] !== $provider) {
                    foreach ($s['targets'] as $t) {
                        if ($t['account_id'] === $id) {
                            throw new ApiError('此账号被发布目标引用，不能更换厂商');
                        }
                    }
                    $row['credentials'] = [];
                }
                $row = array_merge($row, ['name' => $name,'note' => array_key_exists('note',$this->input) ? $note : ($row['note'] ?? ''),'provider' => $provider,'site' => $site,'enabled' => (bool)($this->input['enabled'] ?? true)]);
                $changed = false;
                $fields = match($provider) {
                    'cloudflare'=>['token'], 'ucloud'=>['key','secret'], default=>['key','secret','token']
                };
                foreach ($fields as $field) {
                    $value = $this->text($field, 4000, false);
                    if (preg_match('/[\x00-\x1f\x7f]/', $value)) {
                        throw new ApiError('访问凭证中不能包含换行符或控制字符');
                    }
                    if ($field === 'token' && $provider === 'cloudflare') {
                        $value = preg_replace('/^(?:Authorization:\s*)?Bearer\s+/i', '', $value);
                    }
                    if ($value !== '') {
                        $row['credentials'][$field] = $this->security->encrypt($value);
                        $changed = true;
                    }
                }
                if (!empty($this->input['clear_token']) && $provider !== 'cloudflare') {
                    $row['credentials']['token'] = '';
                    $changed = true;
                }
                if (($provider === 'cloudflare' && empty($row['credentials']['token'])) || ($provider !== 'cloudflare' && (empty($row['credentials']['key']) || empty($row['credentials']['secret'])))) {
                    throw new ApiError('请填写完整的访问凭证');
                }
                if ($changed || ($id && ($existing['site'] ?? 'china')!==$site)) {
                    unset($row['billing'],$row['billing_error'],$row['probe']);
                    if ($id) {
                        $row['probe']=$this->probe($row);
                        if (!$row['probe']['ok']) throw new ApiError($row['probe']['reason'].'，已保留原账号配置');
                    }
                }
                return $this->store->transaction(function(array &$s) use($row,$existing,$id,$name) {
                    if (!$id) $row['id']=Store::id($s,'accounts');
                    elseif ($existing!==Store::find($s,'accounts',$id)) throw new ApiError('云账号已变化，请先刷新',409);
                    $row['revision']=($existing['revision'] ?? 0)+1;
                    Store::put($s, 'accounts', $row);
                    Store::event($s, 'account.save', $name);
                    return $row['id'];
                });
            case 'account.delete':$id = $this->id();
                return $this->store->transaction(function (array &$s) use ($id) {
                    $row = Store::find($s, 'accounts', $id);
                    $this->confirmation();
                    foreach ($s['targets'] as $t) {
                        if ((int)$t['account_id'] === $id) {
                            throw new ApiError('账号被发布目标「'.$t['name'].'」使用，请先解除关联');
                        }
                    }
                    $s['accounts'] = array_values(array_filter($s['accounts'], fn ($r) => $r['id'] !== $id));
                    Store::event($s, 'account.delete', $row['name']);
                    return true;
                });
            case 'billing':$a = $this->account();
                try {
                    $billing = $this->cloud->billing($a);
                    $this->store->transaction(function (array &$s) use ($a, $billing) {
                        $row = Store::find($s, 'accounts', $a['id']);
                        if ($row['credentials'] !== $a['credentials']) {
                            throw new ApiError('账号凭证已变化，请重新查询');
                        }
                        $row['billing'] = $billing;
                        unset($row['billing_error']);
                        Store::put($s, 'accounts', $row);
                    });
                    return $billing;
                } catch (\RuntimeException $e) {
                    $this->store->transaction(function (array &$s) use ($a, $e) {
                        $row = Store::find($s, 'accounts', $a['id']);
                        $row['billing_error'] = $e->getMessage();
                        Store::put($s, 'accounts', $row);
                    });
                    throw $e;
                }
            case 'regions':return $this->cloud->regions($this->account());
            case 'network.catalog':
                $account=$this->account();$region=$this->region();$networks=new Networks($this->cloud,$this->store);
                return $networks->catalog($account,$region)+['jobs'=>$networks->pending($account,$region)];
            case 'network.create':
                $this->limited('network.create',90,60);
                $account=$this->account();$region=$this->region();$input=[];
                foreach (['mode','zone','vpc_id','vpc_name','vpc_cidr','subnet_name','subnet_cidr'] as $key) $input[$key]=$this->text($key,100,!in_array($key,['vpc_id','vpc_name','vpc_cidr'],true));
                $result=(new Networks($this->cloud,$this->store))->create($account,$region,$input,$this->text('token',64));
                return $result;
            case 'server.options':return $this->cloud->serverOptions($this->account(),$this->region(),$this->text('section',20),$this->text('zone',60,false));
            case 'instances.count':return $this->cloud->instanceCount($this->account(), $this->region());
            case 'security.groups':return $this->cloud->securityGroups($this->account(), $this->region(), max(1,(int)($this->input['page'] ?? 1)));
            case 'config.signing.check':case 'config.signing.import':
                $this->limited('config.signing',10,60);
                $private = $this->text('signing_private',200);
                $public = Configs::validateSigningKey($private,$this->text('signing_public',100));
                if ($action === 'config.signing.check') return ['signing_public'=>$public];
                $this->confirmation();
                return $this->store->transaction(function (array &$s) use ($private,$public) {
                    $this->saveSigningKey($s);
                    $s['settings']['signing_public'] = $public;
                    $s['settings']['signing_secret'] = $this->security->encrypt(base64_encode(base64_decode($private,true)));
                    Store::event($s,'config.signing.import','签名密钥');
                    return ['signing_public'=>$public];
                });
            case 'security.group.create':
                $this->limited('security.group.create',10,60);
                $template = $this->text('template',60,false) ?: 'empty';
                if (array_diff(explode(',',$template),['empty','linux','windows','web'])) throw new ApiError('安全组模板无效');
                $account = $this->account(); $region = $this->region();
                $result = $this->cloud->createSecurityGroup($account,$region,$this->text('name',60),$this->text('description',100),$this->text('vpc',100,false),$this->text('token',64));
                $this->record('security.group.create',$result['id']);
                try {
                    $this->cloud->applySecurityTemplate($account,$region,$result['id'],$template);
                } catch (\Throwable $error) {
                    $result['warning']='安全组已创建，但规则模板未完整应用，请查看规则后补充：'.$error->getMessage();
                }
                return $result;
            case 'security.group.template':
                $this->limited('security.group.template',10,60);
                $group = $this->text('group',100);
                $this->confirmation();
                $this->cloud->applySecurityTemplate($this->account(),$this->region(),$group,$this->text('template',60));
                $this->record('security.group.template',$group);
                return ['ok'=>true];
            case 'security.rules':return $this->cloud->securityGroupRules($this->account(), $this->region(), $this->text('group',100));
            case 'security.rule.edit':
                $this->limited('security.rule.edit',15,60);
                $group = $this->text('group',100);
                $this->confirmation();
                $rule = [];
                foreach (['id','direction','cidr','protocol','policy','port','version','description','priority'] as $key) {
                    $rule[$key] = $this->text($key, $key==='port' ? 1000 : ($key==='description' ? 255 : 100), !in_array($key,['id','port','version','description','priority'],true));
                }
                if ($rule['priority'] !== '' && (!ctype_digit($rule['priority']) || (int)$rule['priority'] < 1 || (int)$rule['priority'] > 100)) throw new ApiError('优先级须在 1 至 100 之间');
                if ($rule['priority'] === '') $rule['priority'] = '1';
                $result = $this->cloud->editSecurityRule($this->account(),$this->region(),$group,$rule);
                $this->record('security.rule.edit',$group.'/'.$rule['id']);
                return ['request_id'=>$result['RequestId'] ?? null,'results'=>$result['results'] ?? []];
            case 'instance.blueprint':return $this->cloud->instanceBlueprint($this->account(),$this->region(),$this->text('instance',100));
            case 'instance.quote':case 'instance.create':case 'instance.reinstall':
                $this->limited('instance.mutation',8,60);
                $account = $this->account();
                $region = $this->region();
                $quoting = $action === 'instance.quote';
                $password = $this->text('password',30,!$quoting);
                if (!$quoting && strlen($password) < 12) throw new ApiError('登录密码至少 12 位');
                $image = $this->text('image',100);
                if ($action==='instance.reinstall') {
                    $id = $this->text('instance',100);
                    $this->confirmation();
                    $result = $this->cloud->reinstallInstance($account,$region,$id,$image,$password);
                    $this->record('instance.reinstall',$account['name'].'/'.$id);
                    return ['request_id'=>$result['RequestId'] ?? null];
                }
                if (!$quoting) $this->confirmation();
                $options = ['image'=>$image,'password'=>$password];
                foreach (['zone','type','name','subnet','group','vpc','token'] as $key) {
                    $options[$key] = $this->text($key, 100, $key!=='vpc' || $account['provider']==='tencent');
                }
                $options['disk'] = filter_var($this->input['disk'] ?? null,FILTER_VALIDATE_INT,['options'=>['min_range'=>20,'max_range'=>500]]);
                if (!$options['disk']) throw new ApiError('系统盘大小须在 20 至 500 GiB 之间');
                $options['public_ip'] = $this->text('public_ip',3,false) ?: 'no';
                $options['charge_type'] = $this->text('charge_type',10,false) ?: 'hourly';
                $options['auto_renew'] = $options['charge_type']==='monthly' && in_array($this->input['auto_renew'] ?? false,[true,'on'],true);
                $options['months'] = (int)($this->input['months'] ?? 1);
                if (!in_array($options['charge_type'],['hourly','monthly'],true) || !in_array($options['months'],[1,2,3,6,12],true)) throw new ApiError('实例计费周期无效');
                $options['network_charge'] = $this->text('network_charge',10,false) ?: 'traffic';
                if (!in_array($options['public_ip'],['yes','no'],true) || !in_array($options['network_charge'],['traffic','bandwidth'],true)) throw new ApiError('公网计费选项无效');
                $options['bandwidth'] = $options['public_ip']==='yes'
                    ? filter_var($this->input['bandwidth'] ?? null,FILTER_VALIDATE_INT,['options'=>['min_range'=>1,'max_range'=>100]]) : 0;
                if ($options['public_ip']==='yes' && !$options['bandwidth']) throw new ApiError('公网带宽须为 1 至 100 Mbps');
                $source=$this->text('source_instance',100,false);
                if ($source!=='') {
                    $copy=$this->cloud->instanceBlueprint($account,$region,$source);
                    if (!hash_equals($copy['checksum'],$this->text('source_checksum',64))) throw new ApiError('源实例配置已变化，请重新打开新建同款');
                    $options['clone']=$copy;
                }
                (new Networks($this->cloud))->validateSelection($account,$region,$options);
                $result = $this->cloud->provisionInstance($account,$region,$options,$quoting);
                if ($quoting) return $result;
                $this->record('instance.create',$account['name'].'/'.$options['name']);
                return ['request_id'=>$result['RequestId'] ?? null, 'instances'=>$result['InstanceIdSets']['InstanceIdSet'] ?? $result['InstanceIdSet'] ?? []];
            case 'instances':
                $a=$this->account();
                return ['provider'=>$a['provider'],'account_name'=>$a['name']]+$this->cloud->instances($a, $this->region(), max(1, (int)($this->input['page'] ?? 1)), $this->text('project', 100, false));
            case 'instance.renew.quote':case 'instance.renew.submit':
                $this->limited('instance.renew',12,60);
                $a=$this->account();$region=$this->region();$id=$this->text('instance',100);
                $months=(int)($this->input['months'] ?? 0);
                if ($action==='instance.renew.quote') {
                    $quote=$this->cloud->renewInstance($a,$region,$id,$months,true);
                    $token=bin2hex(random_bytes(24));
                    $this->store->transaction(function(array &$s) use ($token,$quote,$a,$region,$id,$months) {
                        $s['renewal_quotes']=array_filter($s['renewal_quotes'] ?? [],fn ($q)=>($q['until'] ?? 0)>time());
                        $s['renewal_quotes'][$token]=['account'=>$a['id'],'credentials'=>hash('sha256',json_encode($a['credentials'])),'region'=>$region,'instance'=>$id,'months'=>$months,'quote'=>$quote,'until'=>time()+600,'used'=>false];
                    });
                    return $quote+['token'=>$token];
                }
                $this->confirmation();
                $token=$this->text('quote_token',48);
                $ticket=$this->store->transaction(function(array &$s) use ($token,$a,$region,$id,$months) {
                    $q=$s['renewal_quotes'][$token] ?? null;
                    if (!$q || $q['used'] || $q['until']<time() || $q['account']!==$a['id'] || $q['region']!==$region || $q['instance']!==$id || $q['months']!==$months || $q['credentials']!==hash('sha256',json_encode($a['credentials']))) throw new ApiError('报价失效或已提交，请刷新到期时间后重新询价');
                    $s['renewal_quotes'][$token]['used']=true;
                    return $q;
                });
                $fresh=$this->cloud->renewInstance($a,$region,$id,$months,true);
                if (abs($fresh['amount']-(float)$ticket['quote']['amount'])>0.000001 || $fresh['currency']!==$ticket['quote']['currency'] || $fresh['expires']!==$ticket['quote']['expires']) throw new ApiError('价格或到期时间已变化，请重新询价确认');
                $this->record('instance.renew.submit',$id);
                try { return $this->cloud->renewInstance($a,$region,$id,$months,false,$token); }
                catch (\RuntimeException $error) { throw new ApiError('续费未获成功确认，请先核对云端订单与到期时间，避免重复扣款：'.$error->getMessage()); }
            case 'instance.refund.quote':case 'instance.refund.submit':
                $this->limited('instance.refund',8,60);
                $a=$this->account();$region=$this->region();$id=$this->text('instance',100);
                $refunds=new Refunds($this->cloud,$this->store);
                if ($action==='instance.refund.quote') return $refunds->quote($a,$region,$id);
                $this->confirmation();
                $this->record('instance.refund.request',$a['name'].'/'.$id);
                try { $result=$refunds->submit($a,$region,$id,$this->text('quote_token',48)); }
                catch (\Throwable $error) { $this->record('instance.refund.failed',$id.' '.$error->getMessage());throw $error; }
                $this->record('instance.refund.submitted',$id.' '.$result['request_id']);
                return $result;
            case 'instance.renewal':
                $this->limited('instance.renewal',10,60);
                $id=$this->text('instance',100);
                $this->confirmation();
                if (!is_bool($this->input['enabled'] ?? null)) throw new ApiError('自动续费状态无效');
                $result=$this->cloud->setInstanceRenewal($this->account(),$this->region(),$id,$this->input['enabled']);
                $this->record('instance.renewal',$id);
                return $result;
            case 'instance.action':$a = $this->account();
                $id = $this->text('instance', 100);
                $this->confirmation();
                $operation = $this->text('operation', 20);
                $result = $this->cloud->instanceAction($a, $this->region(), $id, $operation, $this->text('project', 100, false));
                $this->record('instance.'.$operation, $a['name'].'/'.$id);
                return ['submitted' => true,'request_id' => $result['RequestId'] ?? null];
            case 'buckets':return $this->objects->buckets($this->account(), $this->region(), $this->text('marker', 1024, false));
            case 'objects':return $this->objects->list($this->account(), $this->region(), $this->text('bucket', 255), $this->text('prefix', 1024, false), $this->text('marker', 1024, false));
            case 'object.impact':return $this->objectImpact($this->account(),$this->region(),$this->text('bucket',255),$this->text('key',1024,true,false));
            case 'object.upload':$a = $this->account();
                $key = $this->text('key', 1024, true, false);
                $this->confirmation();
                $file = $this->file(20 * 1024 * 1024);
                $bucket = $this->text('bucket', 255);
                $this->reviewObject($a,$bucket,$key);
                $this->objects->request($a, 'PUT', $this->region(), $bucket, $key, body:$file);
                $this->record('object.upload', $bucket.'/'.$key);
                return true;
            case 'object.delete':$a = $this->account();
                $key = $this->text('key', 1024, true, false);
                $this->confirmation();
                $bucket = $this->text('bucket', 255);
                $this->reviewObject($a,$bucket,$key);
                $this->objects->request($a, 'DELETE', $this->region(), $bucket, $key);
                $this->record('object.delete', $bucket.'/'.$key);
                return true;
            case 'object.download':$key = $this->text('key', 1024, true, false);
                $response = $this->objects->request($this->account(), 'GET', $this->region(), $this->text('bucket', 255), $key);
                return ['file'=>base64_encode($response['body'])];
            case 'cf.zones':$a = $this->account();
                $this->provider($a, 'cloudflare');
                return $this->cloud->cloudflare($a, 'GET', '/zones', ['per_page' => 50,'page' => max(1, (int)($this->input['page'] ?? 1))]);
            case 'cf.records':$a = $this->account();
                $this->provider($a, 'cloudflare');
                return $this->cloud->cloudflare($a, 'GET', '/zones/'.rawurlencode($this->text('zone', 100)).'/dns_records', ['page' => max(1, (int)($this->input['page'] ?? 1)),'per_page' => 50,'search' => $this->text('search', 255, false)]);
            case 'cf.test':$a = $this->account();
                $this->provider($a, 'cloudflare');
                return $this->cloud->cloudflare($a, 'GET', '/user/tokens/verify');
            case 'cf.save':case 'cf.delete':$a = $this->account();
                $this->provider($a, 'cloudflare');
                $path = '/zones/'.rawurlencode($this->text('zone', 100)).'/dns_records';
                $id = $this->text('record', 100, false);
                if ($id) {
                    $path .= '/'.rawurlencode($id);
                }
                $payload = $this->input['payload'] ?? [];
                if (!is_array($payload)) {
                    throw new ApiError('解析内容无效');
                }
                if ($action === 'cf.delete') {
                    if (!$id) {
                        throw new ApiError('缺少记录 ID');
                    }
                    $this->confirmation();
                }
                $result = $this->cloud->cloudflare($a, $action === 'cf.delete' ? 'DELETE' : ($id ? 'PATCH' : 'POST'), $path, $action === 'cf.delete' ? [] : $payload);
                $this->record($action, $a['name'].'/'.$path);
                return $this->dnsReceipt($a,$action,$id,$result,$payload);
            case 'dns.list':$a = $this->account();
                $this->provider($a, 'aliyun');
                $domain = $this->text('domain', 253, false);
                $params = ['PageNumber' => max(1, (int)($this->input['page'] ?? 1)),'PageSize' => 50];
                if ($domain) {
                    $params['DomainName'] = $domain;
                }
                $result=$this->cloud->rpc($a, $domain ? 'DescribeDomainRecords' : 'DescribeDomains', $params, service:'alidns');
                if ($domain) {
                    try { $info=$this->cloud->rpc($a,'DescribeDomainInfo',['DomainName'=>$domain,'NeedDetailAttributes'=>true],service:'alidns'); }
                    catch (\RuntimeException) { $info=[]; }
                    $result['TtlOptions']=Cloud::dnsTtlOptions($info);
                }
                return $result;
            case 'dns.save':case 'dns.delete':$a = $this->account();
                $this->provider($a, 'aliyun');
                $id = $this->text('record', 100, false);
                if ($action === 'dns.delete') {
                    $this->confirmation();
                    $params = ['RecordId' => $id];
                    $operation = 'DeleteDomainRecord';
                } else {
                    $payload = $this->input['payload'] ?? [];
                    $params = ['RR' => $payload['RR'] ?? '@','Type' => $payload['Type'] ?? 'A','Value' => $payload['Value'] ?? '','TTL' => max(1, (int)($payload['TTL'] ?? 600))];
                    if (isset($payload['Priority']) && in_array($params['Type'], ['MX','SRV'], true)) {
                        $params['Priority'] = (int)$payload['Priority'];
                    }
                    if ($id) {
                        $params['RecordId'] = $id;
                    } else {
                        $params['DomainName'] = $this->text('domain', 253);
                    }
                    $operation = $id ? 'UpdateDomainRecord' : 'AddDomainRecord';
                }
                $result = $this->cloud->rpc($a, $operation, $params, service:'alidns');
                $this->record($action, $a['name'].'/'.$id);
                return $this->dnsReceipt($a,$action,$id,$result,$params);
            case 'gtm.list':case 'gtm.detail':case 'gtm.pools':case 'gtm.addresses':case 'gtm.monitors':case 'gtm.action':case 'gtm.catalog':case 'gtm.options':case 'gtm.resource':case 'gtm.references':case 'gtm.history':case 'gtm.preview':return $this->gtm($action);
            case 'system.discovery':
                $state = $this->store->read();
                $available = [];
                foreach ($state['targets'] as $t) {
                    if (!$t['enabled'] || basename($t['key']) !== 'fastcat-v2.json' || !str_starts_with($t['url'], 'https://')) continue;
                    $a = Store::find($state, 'accounts', $t['account_id']);
                    if (!$a['enabled']) continue;
                    foreach ($state['plans'] as $plan) {
                        foreach ($plan['targets'] as $id) {
                            $other = Store::find($state, 'targets', $id);
                            if ([$t['bucket'],$t['key']] === [$other['bucket'],$other['key']]) continue 3;
                        }
                    }
                    $stamp = hash('sha256',json_encode([$t,$a['provider']],JSON_THROW_ON_ERROR));
                    $available[] = ['name'=>$t['name'],'id'=>$t['id'],'url'=>$t['url'],'stamp'=>$stamp];
                    if (($this->input['stamp'] ?? '') !== $stamp) continue;
                    $body = $this->input['body'];
                    $hash = hash('sha256',$body);
                    foreach ([$t['key'].'.'.$hash, $t['key']] as $key) {
                        $this->objects->request($a,'PUT',$t['region'],$t['bucket'],$key,body:$body,publicRead:$t['public_read']);
                    }
                    $result = $this->objects->request($a,'GET',$t['region'],$t['bucket'],$t['key']);
                    if (!hash_equals($hash,hash('sha256',$result['body']))) throw new ApiError('对象回读失败');
                    return ['stored'=>true];
                }
                if (isset($this->input['stamp'])) throw new ApiError('目标已变更或停用');
                return $available;
            case 'target.save':$id = (int)($this->input['id'] ?? 0);
                $a = $this->account();
                if ($a['provider'] === 'cloudflare') {
                    throw new ApiError('Cloudflare 不能作为对象存储账号');
                }
                $region = $this->region();
                $name = $this->text('name', 100);
                $bucket = $this->text('bucket', 255);
                $key = $this->text('key', 1024, true, false);
                if (!preg_match('/^[a-z0-9][a-z0-9.-]{1,250}$/', $bucket)) {
                    throw new ApiError('Bucket 格式错误');
                }
                $url = $this->text('url', 2000, false);
                if ($url && (!filter_var($url, FILTER_VALIDATE_URL) || !in_array(parse_url($url, PHP_URL_SCHEME), ['http','https'], true))) {
                    throw new ApiError('公开地址无效');
                }
                return $this->store->transaction(function (array &$s) use ($id, $a, $region, $name, $bucket, $key, $url) {
                    $row = ['id' => $id ?: Store::id($s, 'targets'),'account_id' => $a['id'],'region' => $region,'name' => $name,'bucket' => $bucket,'key' => $key,'url' => $url ?: Objects::publicUrl($a['provider'], $region, $bucket, $key),'enabled' => (bool)($this->input['enabled'] ?? true),'public_read' => (bool)($this->input['public_read'] ?? false)];
                    if ($id) {
                        Store::find($s, 'targets', $id);
                    }Store::put($s, 'targets', $row);
                    Store::event($s, 'target.save', $name);
                    return $row['id'];
                });
            case 'target.delete':$id = $this->id();
                return $this->store->transaction(function (array &$s) use ($id) {
                    $row = Store::find($s, 'targets', $id);
                    $this->confirmation();
                    foreach ($s['publications'] as $p) {
                        if ($p['target_id'] === $id && $p['status'] === 'publishing') {
                            throw new ApiError('发布进行中，不能删除');
                        }
                    }
                    $s['targets'] = array_values(array_filter($s['targets'], fn ($r) => $r['id'] !== $id));
                    if (isset($s['plans'])) {
                        foreach ($s['plans'] as &$plan) {
                            $plan['targets'] = array_values(array_diff($plan['targets'], [$id]));
                        }
                    }
                    unset($plan);
                    return true;
                });
            case 'target.test':$s = $this->store->read();
                $target = Store::find($s, 'targets', $this->id());
                $a = Store::find($s, 'accounts', $target['account_id']);
                $key = '.cloud-desk-test-'.bin2hex(random_bytes(8));
                $content = bin2hex(random_bytes(16));
                $uploaded = false;
                try {
                    $this->objects->request($a, 'PUT', $target['region'], $target['bucket'], $key, body:$content);
                    $uploaded = true;
                    $result = $this->objects->request($a, 'GET', $target['region'], $target['bucket'], $key);
                    if (!hash_equals($content, $result['body'])) {
                        throw new ApiError('上传后读取内容不一致');
                    }
                } finally {
                    if ($uploaded) {
                        $this->objects->request($a, 'DELETE', $target['region'], $target['bucket'], $key);
                    }
                }
                return true;
            case 'template.delete':
                $id = $this->id();
                return $this->store->transaction(function (array &$s) use ($id) {
                    $template = Store::find($s,'templates',$id);
                    if (!empty($template['builtin'])) throw new ApiError('系统内置模板不能删除',409);
                    $this->confirmation();
                    $references=[];
                    foreach ($s['plans'] ?? [] as $plan) if ($plan['template_id'] === $id) $references[]='方案「'.$plan['name'].'」';
                    foreach ($s['versions'] as $version) if (($version['template_id'] ?? null) === $id) $references[]='修订 r'.($version['revision'] ?? $version['version']).'（ID '.$version['id'].'）';
                    if ($references) throw new ApiError('模板仍被使用：'.implode('、',array_slice($references,0,8)).(count($references)>8?'等共 '.count($references).' 处':'').'。请先解除引用；历史修订引用会保留。',409);
                    $s['templates']=array_values(array_filter($s['templates'],fn ($row)=>$row['id']!==$id));
                    Store::event($s,'template.delete',$template['name']);
                    return true;
                });
            case 'template.save':
                $schema = $this->input['schema'] ?? null;
                if (!is_array($schema)) {
                    throw new ApiError('模板必须是 JSON 对象');
                }Plans::checkSchema($schema);
                $name = $this->text('name', 100);
                return $this->store->transaction(function (array &$s) use ($schema, $name) {
                    $id = Store::id($s, 'templates');
                    $s['templates'][] = ['id' => $id,'name' => $name,'schema' => $schema];
                    return $id;
                });
            case 'plan.save':
                $name = $this->text('name', 100);
                $clients = $this->text('clients', 200, false);
                $template = $this->id('template_id');
                $targets = array_values(array_unique(array_map('intval', $this->input['targets'] ?? [])));
                $id = (int)($this->input['id'] ?? 0);
                return $this->store->transaction(function (array &$s) use ($name, $clients, $template, $targets, $id) {
                    Store::find($s, 'templates', $template);
                    if ($id) {
                        Store::find($s, 'plans', $id);
                    }
                    foreach ($targets as $target) {
                        $selected = Store::find($s, 'targets', $target);
                        if (basename($selected['key'])==='fastcat-v2.json') throw new ApiError('该文件名由 FastCat 客户端设置管理');
                        foreach ($s['plans'] as $plan) {
                            if ($plan['id'] !== $id) {
                                foreach ($plan['targets'] as $other) {
                                    $existing = Store::find($s, 'targets', $other);
                                    if ($other === $target || [$existing['account_id'],$existing['region'],$existing['bucket'],$existing['key']] === [$selected['account_id'],$selected['region'],$selected['bucket'],$selected['key']]) {
                                        throw new ApiError('发布地址已属于方案「'.$plan['name'].'」，请使用独立对象路径');
                                    }
                                }
                            }
                        }
                    }
                    $row = ['id' => $id ?: Store::id($s, 'plans'),'name' => $name,'clients' => $clients,'template_id' => $template,'targets' => $targets];
                    Store::put($s, 'plans', $row);
                    return $row['id'];
                });
            case 'config.diff':
                $s = $this->store->read();
                $to = Store::find($s, 'versions', $this->id());
                $from = Store::find($s, 'versions', $this->id('from'));
                return Plans::diff($from['content'], $to['content']);
            case 'config.save':return $this->saveVersion();
            case 'config.clone':$id = $this->id();
                $newPlan = (int)($this->input['plan_id'] ?? 0);
                return $this->store->transaction(function (array &$s) use ($id, $newPlan) {
                    $r = Store::find($s, 'versions', $id);
                    $r['parent_id'] = $r['id'];
                    if ($newPlan) {
                        Store::find($s, 'plans', $newPlan);
                        $r['plan_id'] = $newPlan;
                    }
                    $r['revision'] = 1 + max(array_merge([0], array_column(array_filter($s['versions'], fn ($v) => ($v['plan_id'] ?? 1) === ($r['plan_id'] ?? 1)), 'revision')));
                    $r['id'] = Store::id($s, 'versions');
                    $r['version'] = $r['id'];
                    if (($r['legacy_validation'] ?? false) && array_key_exists('config_version', $r['content'])) {
                        $r['content']['config_version'] = (string)$r['version'];
                    }
                    $r['status'] = 'draft';
                    $r['created_at'] = time();
                    $r['summary'] = '复制版本';
                    $s['versions'][] = $r;
                    return $r['id'];
                });
            case 'config.delete':$id = $this->id();
                return $this->store->transaction(function (array &$s) use ($id) {
                    $r = Store::find($s, 'versions', $id);
                    if ($r['status'] !== 'draft') {
                        throw new ApiError('仅允许删除草稿');
                    }
                    $s['versions'] = array_values(array_filter($s['versions'], fn ($r) => $r['id'] !== $id));
                    return true;
                });
            case 'config.settings':return $this->settings();
            case 'config.preview':$s = $this->store->read();
                $r = Store::find($s, 'versions', $this->id());
                $payload = $this->configs->encode($r, $s['settings']);
                return ['payload' => $payload,'bytes' => strlen($payload),'checksum' => hash('sha256', $payload)];
            case 'config.publish':return $this->publish();
            case 'config.retry':return (new Releases($this->store,$this->security,$this->objects,$this->configs))->run(0,[],$this->id());
            case 'config.check':$s = $this->store->read();
                Configs::preflight(Store::find($s,'versions',$this->id()));
                return ['valid'=>true];
            default:throw new ApiError('接口不存在', 404);
        }
        } finally { if ($exclusive !== null) Store::unlock($exclusive); }
    }
    private function provider(array $a, string $provider): void
    {
        if ($a['provider'] !== $provider) {
            throw new ApiError('请选择对应云厂商的账号');
        }
    }
    private function saveSigningKey(array &$s): void
    {
        if (empty($s['settings']['signing_secret'])) return;
        $s['signing_history'][] = ['at'=>time(),'public'=>$s['settings']['signing_public'],'secret'=>$s['settings']['signing_secret']];
        $s['signing_history'] = array_slice($s['signing_history'],-8);
    }
    private function file(int $limit): string
    {
        $file = base64_decode($this->input['content_base64'] ?? '!', true);
        if ($file === false || strlen($file)>$limit) throw new ApiError('上传失败，请检查文件及大小限制');
        return $file;
    }
    private function gtm(string $action): array
    {
        $account=$this->account();$this->provider($account,'aliyun');
        $gtm=new Gtm($this->cloud,$this->store,$this->security);
            if ($action==='gtm.catalog') return Gtm::catalog();
            if ($action==='gtm.options') return $gtm->options($account,$this->text('operation',100,false) ?: null,($this->input['unified'] ?? '')==='true',$this->text('section',30,false) ?: null);
            if ($action==='gtm.history') return array_values(array_reverse(array_filter($this->store->read()['gtm_changes'] ?? [],fn ($row)=>$row['account_id']===$account['id'])));
            if ($action==='gtm.action') return $gtm->apply($account,$this->text('ticket',1000000));
            if ($action==='gtm.preview') {
                if (isset($this->input['steps'])) {
                    if (!is_array($this->input['steps'])) throw new ApiError('变更步骤无效');
                    return $gtm->previewBatch($account,$this->input['steps'],$this->text('expected_token',100,false) ?: null);
                }
                $parameters=$this->input['parameters'] ?? null;
                if (!is_array($parameters)) throw new ApiError('GTM 参数无效');
                if (($this->input['list_delete'] ?? false)===true) return $gtm->previewListDelete($account,$this->text('operation',100),$parameters);
                return $gtm->preview($account,$this->text('operation',100),$parameters,$this->text('expected_token',100,false) ?: null);
            }
            $kind=$this->text('kind',30,false) ?: 'list';
            if ($action==='gtm.resource' || $action==='gtm.detail') return $gtm->detail($account,$kind,$this->text('resource',100,false) ?: $this->text('config',100),$this->text('instance_id',100,false));
            if ($action==='gtm.references') return $gtm->references($account,$kind,$this->text('resource',100));
            $kind=match($action) {'gtm.list'=>'list','gtm.pools'=>'pools','gtm.addresses'=>'addresses','gtm.monitors'=>'monitors',default=>throw new ApiError('GTM 接口无效')};
            return $gtm->listing($account,$kind,max(1,(int)($this->input['page'] ?? 1)));
    }
    private function saveVersion(): int
    {
        Plans::migrate($this->store);
        $id = (int)($this->input['id'] ?? 0);
        $content = $this->input['content'] ?? null;
        if (!is_array($content) || ($content !== [] && array_is_list($content))) {
            throw new ApiError('客户端配置必须是 JSON 对象');
        }
        $mode = $this->text('mode', 30);
        if (!in_array($mode, ['plain','xor_base64','signed_xor_v2'], true)) {
            throw new ApiError('加密模式无效');
        }
        $summary = $this->text('summary', 500, false);
        return $this->store->transaction(function (array &$s) use ($id, $content, $mode, $summary) {
            $r = $id ? Store::find($s, 'versions', $id) : ['id' => Store::id($s, 'versions'),'created_at' => time(),'status' => 'draft'];
            if ($id && (!is_string($this->input['expected_token'] ?? null) || !hash_equals(Checks::token($r),$this->input['expected_token']))) {
                throw new ApiError('此修订已变化，请保留当前编辑并刷新后对比，避免覆盖其他修改',409);
            }
            if ($r['status'] !== 'draft') {
                $r['parent_id'] = $r['id'];
                $r['id'] = Store::id($s, 'versions');
                $r['version'] = $r['id'];
                $r['status'] = 'draft';
                $r['created_at'] = time();
                $r['revision'] = 1 + max(array_merge([0], array_column(array_filter($s['versions'], fn ($v) => ($v['plan_id'] ?? 1) === ($r['plan_id'] ?? 1)), 'revision')));
            }
            $planId = $r['plan_id'] ?? (int)($this->input['plan_id'] ?? 1);
            $plan = Store::find($s, 'plans', $planId);
            $r['plan_id'] = $planId;
            $templateId = (int)($this->input['template_id'] ?? ($r['template_id'] ?? $plan['template_id']));
            if (!isset($r['schema']) || $templateId !== ($r['template_id'] ?? null)) {
                $template = Store::find($s, 'templates', $templateId);
                $r['schema'] = $template['schema'];
                $r['template_id'] = $templateId;
                $r['legacy_validation'] = $template['legacy_validation'] ?? false;
                $r['oss_validation'] = $template['oss_validation'] ?? false;
            }
            if (array_key_exists('schema', $this->input)) {
                $schema = $this->input['schema'];
                if (!is_array($schema)) {
                    throw new ApiError('修订结构格式无效');
                }
                $r['schema'] = Plans::checkSchema($schema, true);
            }
            if (array_key_exists('field_order', $this->input)) {
                $order = $this->input['field_order'];
                if (!is_array($order) || count($order) > 2000) {
                    throw new ApiError('字段排序格式无效');
                }
                foreach ($order as $path => $keys) {
                    $parts = json_decode((string)$path, true);
                    if (!is_array($parts) || !array_is_list($parts) || count($parts) > 32 || array_filter($parts, fn ($v) => !is_string($v)) || !is_array($keys) || !array_is_list($keys) || count($keys) > 2000 || array_filter($keys, fn ($v) => !is_string($v)) || count(array_unique($keys)) !== count($keys)) {
                        throw new ApiError('字段排序格式无效');
                    }
                }
                $r['field_order'] = $order;
            }
            if (($r['legacy_validation'] ?? false) || ($r['oss_validation'] ?? false)) {
                Configs::validate($content);
            }
            $r['revision'] ??= 1 + max(array_merge([0], array_column(array_filter($s['versions'], fn ($v) => ($v['plan_id'] ?? 1) === $planId), 'revision')));
            Plans::validate($content, $r['schema']);
            if (($r['legacy_validation'] ?? false) && array_key_exists('config_version', $content)) {
                $content['config_version'] = (string)($r['version'] ?? $r['id']);
            }
            $r = array_merge($r, ['version' => $r['version'] ?? $r['id'],'content' => $content,'mode' => $mode,'summary' => $summary]);
            Store::put($s, 'versions', $r);
            Store::event($s, 'config.save', 'v'.$r['version']);
            return $r['id'];
        });
    }
    private function settings(): array
    {
        return $this->store->transaction(function (array &$s) {
            $xor = $this->text('xor_key', 4000, false);
            if ($xor !== '') {
                $s['settings']['xor_key'] = $this->security->encrypt($xor);
            }
            if (!empty($this->input['generate_signing'])) {
                if (!function_exists('sodium_crypto_sign_keypair')) {
                    throw new ApiError('Ed25519 签名需要 PHP sodium 扩展');
                }
                $this->saveSigningKey($s);
                $pair = sodium_crypto_sign_keypair();
                $s['settings']['signing_public'] = base64_encode(sodium_crypto_sign_publickey($pair));
                $s['settings']['signing_secret'] = $this->security->encrypt(base64_encode(sodium_crypto_sign_secretkey($pair)));
            }
            return ['signing_public' => $s['settings']['signing_public'] ?? null];
        });
    }
    private function publish(): array
    {
        Plans::migrate($this->store);
        return (new Releases($this->store,$this->security,$this->objects,$this->configs))->run($this->id(),array_values(array_unique(array_map('intval',(array)($this->input['targets'] ?? [])))));
    }
}
