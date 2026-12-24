<?php

declare(strict_types=1);
namespace CloudDesk;

/** Refunds deliberately exclude pay-as-you-go termination and recycle-bin destruction. */
final class Refunds
{
    public function __construct(private Cloud $cloud, private Store $store) {}

    private function key(array $a, string $region, string $id): string
    {
        return hash('sha256',json_encode([$a['provider'],$a['id'],$region,$id]));
    }
    private function pending(array $state, string $key): void
    {
        if (isset($state['refund_operations'][$key])) throw new ApiError('此实例已有退订请求，请到云端核对订单和实例状态；为避免重复释放，不再提交');
    }
    private function price(array $a, string $region, string $id): array
    {
        $ali=$a['provider']==='aliyun';
        if (!$ali && $a['provider']!=='tencent') throw new ApiError('此厂商暂不支持退订退款');
        $row=$this->cloud->instanceDetail($a,$region,$id);
        $state=Cloud::instanceState($row['Status'] ?? $row['InstanceState'] ?? '');
        if (($row['InstanceChargeType'] ?? '')!==($ali ? 'PrePaid' : 'PREPAID') || !$state['allowed_actions']) throw new ApiError('仅支持运行中或已关机的包年包月实例退订，回收站实例和按量实例不能在此操作');
        $result=$this->cloud->rpc($a,$ali ? 'InquiryPriceRefundInstance' : 'InquiryPriceTerminateInstances',$ali ? ['ProductCode'=>'ecs','ProductType'=>'','InstanceId'=>$id] : ['InstanceIds'=>[$id]],$region,service:$ali ? 'business' : 'ecs',method:'POST');
        if ($ali) {
            if (($result['Success'] ?? false)!==true) throw new ApiError('云端不允许退订：'.($result['Message'] ?? $result['Code'] ?? '请到控制台核对资格'));
            $price=$result['Data'] ?? [];
            if (($price['InstanceId'] ?? '')!==$id) throw new ApiError('退订报价实例不匹配');
            $amount=$price['RefundAmount'] ?? null; $currency=$price['Currency'] ?? '';
            $detail='实例将立即退订释放，资源无法恢复。系统盘及随实例释放的磁盘数据将丢失，请先备份；独立资源可能继续计费。';
        } else {
            $prices=array_values(array_filter($result['InstanceRefundsSet'] ?? [],fn($p)=>($p['InstanceId'] ?? '')===$id));
            if (count($prices)!==1) throw new ApiError('云端未返回此实例的退订报价');
            $price=$prices[0];$amount=$price['Refunds'] ?? null;
            $currency=($a['site'] ?? 'china')==='international' ? 'USD' : 'CNY';
            $detail='实例将退还并停止服务，进入回收流程。请先备份系统盘及随实例释放的数据盘；保留独立计费数据盘和弹性公网 IP，它们可能继续计费。';
        }
        if (!is_numeric($amount) || !is_finite((float)$amount) || (float)$amount<=0 || !preg_match('/^[A-Z]{3}$/D',$currency)) throw new ApiError('云端未返回大于零的有效退款报价，已停止退订，请到控制台核对');
        return ['instance'=>$id,'name'=>$row['InstanceName'] ?? $row['Name'] ?? $id,'amount'=>(float)$amount,'currency'=>$currency,'status'=>$state['status_label'],'expires'=>$row['ExpiredTime'] ?? null,'impact'=>$detail,'detail'=>$price['PriceDetail'] ?? '',
            'fingerprint'=>hash('sha256',json_encode([$row['InstanceChargeType'],$row['ExpiredTime'] ?? null,$row['SystemDisk'] ?? null,$row['DataDisks'] ?? null,$row['Status'] ?? $row['InstanceState'] ?? ''])),'request_id'=>$result['RequestId'] ?? ''];
    }
    public function quote(array $a, string $region, string $id): array
    {
        $key=$this->key($a,$region,$id);$this->pending($this->store->read(),$key);
        $quote=$this->price($a,$region,$id);$token=bin2hex(random_bytes(24));
        $this->store->transaction(function(array &$s) use($a,$region,$id,$key,$token,$quote) {
            $this->pending($s,$key);
            $s['refund_quotes']=array_filter($s['refund_quotes'] ?? [],fn($q)=>$q['until']>time());
            $s['refund_quotes'][$token]=['key'=>$key,'credentials'=>hash('sha256',json_encode($a['credentials'])),'quote'=>$quote,'until'=>time()+300,'used'=>false];
        });
        unset($quote['fingerprint']);
        return $quote+['token'=>$token];
    }
    public function submit(array $a, string $region, string $id, string $token): array
    {
        $key=$this->key($a,$region,$id);
        $ticket=$this->store->transaction(function(array &$s) use($a,$key,$token) {
            $this->pending($s,$key);$q=$s['refund_quotes'][$token] ?? null;
            if (!$q || $q['used'] || $q['until']<=time() || $q['key']!==$key || $q['credentials']!==hash('sha256',json_encode($a['credentials']))) throw new ApiError('退款报价失效或已使用，请重新查询');
            $s['refund_quotes'][$token]['used']=true;
            return $q;
        });
        $fresh=$this->price($a,$region,$id);$old=$ticket['quote'];
        if ($fresh['amount']!==(float)$old['amount'] || $fresh['currency']!==$old['currency'] || $fresh['fingerprint']!==$old['fingerprint']) throw new ApiError('退款金额或实例配置状态已变化，请重新查询并确认');
        // Claim across all quote tokens, including simultaneous submissions. Never retry mutations.
        $this->store->transaction(function(array &$s) use($key,$id) {
            $this->pending($s,$key);$s['refund_operations'][$key]=['instance'=>$id,'status'=>'pending','time'=>time()];
        });
        try {
            $ali=$a['provider']==='aliyun';
            $r=$this->cloud->rpc($a,$ali ? 'RefundInstance' : 'TerminateInstances',$ali ? ['InstanceId'=>$id,'ProductCode'=>'ecs','ProductType'=>'','ImmediatelyRelease'=>'1','ClientToken'=>$token] : ['InstanceIds'=>[$id],'ReleaseAddress'=>false,'ReleasePrepaidDataDisks'=>false],$region,service:$ali ? 'business' : 'ecs',method:'POST');
            if ($ali && (($r['Success'] ?? false)!==true || empty($r['Data']['OrderId']))) throw new ApiError('云端未确认退款订单：'.($r['Message'] ?? '请核对订单'));
            if (empty($r['RequestId'])) throw new ApiError('云端未返回请求编号');
            $result=['submitted'=>true,'request_id'=>$r['RequestId'],'order_id'=>$r['Data']['OrderId'] ?? null];
            $this->store->transaction(function(array &$s) use($key,$result) {$s['refund_operations'][$key]+=$result;$s['refund_operations'][$key]['status']='submitted';});
            return $result;
        } catch (\Throwable $error) {
            $this->store->transaction(function(array &$s) use($key) {$s['refund_operations'][$key]['status']='uncertain';});
            throw new ApiError('退订未获成功确认，请先到云端核对订单与实例状态，不要重复提交：'.$error->getMessage());
        }
    }
}
