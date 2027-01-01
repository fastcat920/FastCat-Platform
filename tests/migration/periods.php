<?php
// Execute only the pure date service in the separate offline FC-Board tree.
if (PHP_SAPI !== 'cli') { exit(1); }
require __DIR__.'/../../../FC-Board/app/Services/NewTrafficPeriod.php';
date_default_timezone_set('Asia/Shanghai');
foreach (['2026-01-30 23:59:59','2026-02-01','2026-02-28','2026-12-31 23:59:59','2028-02-28','2028-02-29','2028-03-01'] as $start) {
    $now=new DateTimeImmutable($start);
    foreach (['2026-02-28','2026-03-25','2026-03-26','2026-05-31','2027-05-30','2028-02-29 18:00:00','2032-02-29 12:03:04'] as $end) {
        $exp=strtotime($end);
        foreach ([0,1,2,3,4] as $method) {
            foreach ([0,$now->modify('+42 days')->getTimestamp()] as $hold) {
                if ($method===1&&$hold) continue;
                $reset=App\Services\NewTrafficPeriod::nextResetAt($now,$exp,$method,$hold);
                $advance=App\Services\NewTrafficPeriod::preview(true,false,$method,100,100,$exp,$hold,$now);
                echo json_encode([$now->getTimestamp(),$exp,$method,$hold,$reset??0,$advance['new_expires_at']??0,$advance['hold_until']??0])."\n";
            }
        }
    }
}
