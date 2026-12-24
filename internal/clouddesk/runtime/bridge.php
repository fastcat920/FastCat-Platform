<?php
declare(strict_types=1);
namespace CloudDesk;

// Private CLI entrypoint. It never handles an HTTP request.
if (PHP_SAPI !== 'cli') exit(1);
foreach (['Store','Security','Api','Cloud','Objects','Configs','Checks','Plans','Releases','Gtm','Notifications','Certificates'] as $file) {
    require_once __DIR__.'/'.$file.'.php';
}
try {
    $request=json_decode(fgets(STDIN),true,512,JSON_THROW_ON_ERROR);
    $api=new Api($request['key'],$request['input'],$request['actor']);
    $action=$request['action'];
    unset($request);
    $value=$api->dispatch($action);
    Store::send(['op'=>'result','value'=>$value]);
} catch (ApiError $e) {
    Store::send(['op'=>'error','status'=>$e->status,'message'=>$e->getMessage()]);
} catch (\JsonException $e) {
    Store::send(['op'=>'error','status'=>422,'message'=>'JSON 格式错误，请检查后重试']);
} catch (GtmRequestError $e) {
    Store::send(['op'=>'error','status'=>422,'message'=>$e->getMessage(),'details'=>$e->details]);
} catch (\Throwable $e) {
    $text=$e instanceof \RuntimeException ? $e->getMessage() : '操作未完成，请检查参数或云资源运行环境';
    Store::send(['op'=>'error','status'=>422,'message'=>$text]);
}
