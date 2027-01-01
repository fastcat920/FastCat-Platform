<?php
// Offline compatibility adapter. Load only the old pure policy/renderer
// classes, without bootstrapping Laravel, a DB, queue or cache.
use App\Services\NodeEntryPoolService as Policy;
use App\Services\NodeSecurity\UaClassifierService as Classifier;
use App\Protocols\FastCatV1;

if (PHP_SAPI !== 'cli') { exit(1); }
ini_set('display_errors','0');
ini_set('log_errors','0');
set_error_handler(static function($n,$msg) { if (error_reporting() & $n) throw new RuntimeException('legacy render warning'); });
set_exception_handler(static function(Throwable $e) {
    fwrite(STDERR, get_class($e).' '.basename($e->getFile()).'@'.$e->getLine()."\n");
    exit(1);
});
function base_path(){ return getenv('FCBOARD_LIBRARY') ?: (is_dir(__DIR__.'/FC-Board') ? __DIR__.'/FC-Board' : dirname(__DIR__,3).'/FC-Board'); }
function config($key,$fallback=null){ return $GLOBALS['config'][$key]??$fallback; }
function app($type){ if ($type!==App\Services\FastCatSubscriptionCipher::class) throw new LogicException(); return new $type(); }
final class File{
    // Never read a real, mutable site overlay during preflight.
    public static function exists($path){ return false; }
}
require_once base_path().'/vendor/symfony/deprecation-contracts/function.php';
spl_autoload_register(static function(string $name) {
    foreach (['App\\'=>'app/', 'Symfony\\Component\\Yaml\\'=>'vendor/symfony/yaml/'] as $prefix=>$root) {
        if (strpos($name,$prefix)!==0) continue;
        $path=base_path().'/'.$root.str_replace('\\','/',substr($name,strlen($prefix))).'.php';
        if (is_file($path)) require_once $path;
    }
});
$input=json_decode(stream_get_contents(STDIN,4194305),true,20,JSON_THROW_ON_ERROR);
$config=[
  'fastcat.subscription.enabled'=>true,
  'fastcat.subscription.active_kid'=>$input['kid'],
  'fastcat.subscription.current.kid'=>$input['kid'],
  'fastcat.subscription.current.key'=>$input['key'],
  'v2board.app_name'=>'FastCat'
];
$ua=trim($input['agent']);
$client=(new Classifier())->classify($ua);
$client['user_agent']=$ua;
// Original classifier predates Apple's TV app. Respect its explicit platform.
if (preg_match('~\bplatform[/\s:_-]*tvos\b~i',$ua)) $client['client_platform']='tvOS';
$servers=[];
$names=[];
foreach ($input['nodes'] as $node) {
    $match=null;
    // Both arrays arrive sorted by legacy priority then ID. Expansion occurs
    // after account/group authorization, in exactly one policy layer.
    foreach ($node['policies'] as $rule) {
        if (!empty($rule['disabled'])) continue;
        if (Policy::clientPolicyMatches((object)$rule,$client)) { $match=$rule; break; }
    }
    if (!Policy::clientVisibilityAllows($node['visibility'],$match!==null,($match['visibility']??'')?:null)) continue;
    $mode=($match['delivery_mode']??'')?:$node['mode'];
    $kind=$node['kind']??'v2node';
    $key=$kind.':'.$node['id'];
    $o=$node['options']??[];
    $network=[];
    if (!empty($o['host'])) {
        $network['host']=$o['host'];
        $network['headers']=['Host'=>$o['host']];
    }
    if (isset($o['path'])) $network['path']=$o['path'];
    if (isset($o['service_name'])) $network['serviceName']=$o['service_name'];
    if (isset($o['http_mode'])) $network['mode']=$o['http_mode'];
    $tls=[
        'server_name'=>$node['sni'],'serverName'=>$node['sni'],
        'allow_insecure'=>!empty($o['allow_insecure']),'allowInsecure'=>!empty($o['allow_insecure']),
        'fcn_trust_mode'=>$node['pin']===''?'ca':'spki','fcn_spki_sha256'=>$node['pin'],
        'short_id'=>$o['short_id']??'','public_key'=>$o['public_key']??'',
        'ech'=>$o['ech']??'','ech_config'=>$o['ech_config']??'','fingerprint'=>$o['fingerprint']??'',
    ];
    $settings=[
        'tls'=>$o['tls']??0,'tls_settings'=>$tls,'server_name'=>$node['sni'],
        'network'=>$o['network']??'tcp','network_settings'=>$network,
        'flow'=>$o['flow']??'','cipher'=>$o['cipher']??'','created_at'=>$o['created_at']??0,
        'zero_rtt_handshake'=>!empty($o['zero_rtt_handshake']),'disable_sni'=>!empty($o['disable_sni']),
        'insecure'=>!empty($o['allow_insecure']),'congestion_control'=>$o['congestion_control']??'cubic',
        'udp_relay_mode'=>$o['udp_relay_mode']??'native','up_mbps'=>$o['up_mbps']??0,'down_mbps'=>$o['down_mbps']??0,
        'version'=>$node['protocol']==='hysteria2'?2:1,
    ];
    if (!empty($o['obfs'])) {
        $settings['obfs']=$o['obfs'];
        $settings['obfs_password']=$node['obfs_password']??'';
        if (!empty($o['host'])) $settings['obfs-host']=$o['host'];
        if (!empty($o['path'])) $settings['obfs-path']=$o['path'];
    }
    if (!empty($node['encryption_settings'])) {
        $settings['encryption']=$node['encryption'];
        $settings['encryption_settings']=$node['encryption_settings']+['mode'=>'native','rtt'=>'1rtt'];
    }
    foreach ($node['entries'] as $entry) {
        if (!empty($entry['disabled'])) continue;
        if ($mode==='primary_only'&&!$entry['primary']) continue;
        $name=$node['name'].($mode==='primary_only'?'':'｜'.($entry['primary']?'主入口':$entry['name']));
        if (isset($names[$name])) throw new RuntimeException();
        $names[$name]=true;
        $servers[]=$settings+['type'=>$kind,'protocol'=>$node['protocol'],'name'=>$name,
          'id'=>$node['id'],'host'=>$entry['host'],'port'=>$entry['ports']??$entry['port'],
          '_entry_mode'=>$mode,'_entry_logical_name'=>$node['name'],'_entry_logical_key'=>$key,
          '_entry_check_url'=>($match['check_url']??'')?:$node['check_url'],
          '_entry_check_interval'=>($match['check_interval']??0)?:$node['check_interval']];
    }
}
if (!$servers) {exit(3);}
$renderer=new FastCatV1($input['user'],FastCatV1::compatibleServers($servers,true));
echo $renderer->handle();
