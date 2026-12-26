//go:build darwin && cgo && !ios && !macvpn

#import <Foundation/Foundation.h>
#import <SystemConfiguration/SystemConfiguration.h>
#import <Security/Authorization.h>
#include <string.h>

char *fcpService(void) {
    @autoreleasepool {
        SCDynamicStoreRef store = SCDynamicStoreCreate(NULL, CFSTR("FastCat"), NULL, NULL);
        if (!store) return NULL;
        char *value = NULL;
        for (NSString *group in @[@"State:/Network/Global/IPv4", @"State:/Network/Global/IPv6"]) {
            CFPropertyListRef dict = SCDynamicStoreCopyValue(store, (CFStringRef)group);
            if (dict && CFGetTypeID(dict) == CFDictionaryGetTypeID()) {
                id name = [(NSDictionary *)dict objectForKey:@"PrimaryService"];
                if ([name isKindOfClass:NSString.class]) value = strdup([name UTF8String]);
            }
            if (dict) CFRelease(dict);
            if (value) break;
        }
        CFRelease(store);
        return value;
    }
}

static NSDictionary *decode(const char *data) {
    NSData *json = [NSData dataWithBytes:data length:strlen(data)];
    id obj = [NSJSONSerialization JSONObjectWithData:json options:0 error:nil];
    return [obj isKindOfClass:NSDictionary.class] ? obj : nil;
}

// Only these six fields are touched, in one preferences commit. Do not copy
// the rest of the user's network configuration to the recovery journal.
static char *transaction(SCPreferencesRef prefs, SCNetworkProtocolRef proto,
                         NSDictionary *from, NSDictionary *to) {
    if (!SCNetworkProtocolGetEnabled(proto)) return NULL;
    NSDictionary *config = (NSDictionary *)SCNetworkProtocolGetConfiguration(proto);
    for (NSString *key in @[@"ProxyAutoConfigEnable", @"ProxyAutoDiscoveryEnable", @"SOCKSEnable",
                              @"HTTPProxyAuthenticated", @"HTTPSProxyAuthenticated"]) {
        if ([[config objectForKey:key] boolValue]) return NULL;
    }
    NSMutableDictionary *seen = [NSMutableDictionary dictionary];
    for (NSString *key in @[@"HTTPEnable", @"HTTPProxy", @"HTTPPort",
                            @"HTTPSEnable", @"HTTPSProxy", @"HTTPSPort"]) {
        id val = [config objectForKey:key];
        if (!val) seen[key] = @"-";
        else if ([key hasSuffix:@"Proxy"] && [val isKindOfClass:NSString.class])
            seen[key] = [@"+" stringByAppendingString:val];
        else if (![key hasSuffix:@"Proxy"] && [val isKindOfClass:NSNumber.class])
            seen[key] = [val stringValue];
        else return NULL;
    }
    if (to) {
        if (![seen isEqualToDictionary:from]) return NULL;
        NSMutableDictionary *next = [NSMutableDictionary dictionaryWithDictionary:config ?: @{}];
        for (NSString *key in seen) {
            NSString *value = to[key];
            if ([value isEqual:@"-"]) [next removeObjectForKey:key];
            else if ([key hasSuffix:@"Proxy"]) next[key] = [value substringFromIndex:1];
            else next[key] = @([value intValue]);
        }
        if (!SCNetworkProtocolSetConfiguration(proto, (CFDictionaryRef)next) ||
            !SCPreferencesCommitChanges(prefs) || !SCPreferencesApplyChanges(prefs)) return NULL;
    }
    NSData *json = [NSJSONSerialization dataWithJSONObject:seen options:0 error:nil];
    return json ? strndup([json bytes], [json length]) : NULL;
}

char *fcpProxy(const char *scope, const char *expected, const char *target) {
    @autoreleasepool {
        NSDictionary *to = decode(target);
        AuthorizationRef auth = NULL;
        if (to && AuthorizationCreate(NULL, kAuthorizationEmptyEnvironment,
                                      kAuthorizationFlagDefaults, &auth) != errAuthorizationSuccess) return NULL;
        SCPreferencesRef prefs = auth
            ? SCPreferencesCreateWithAuthorization(NULL, CFSTR("FastCat"), NULL, auth)
            : SCPreferencesCreate(NULL, CFSTR("FastCat"), NULL);
        char *result = NULL;
        if (prefs && (!to || SCPreferencesLock(prefs, false))) {
            SCNetworkServiceRef service = SCNetworkServiceCopy(prefs, (CFStringRef)@(scope));
            SCNetworkProtocolRef proto = service ?
                SCNetworkServiceCopyProtocol(service, kSCEntNetProxies) : NULL;
            if (proto) {
                result = transaction(prefs, proto, decode(expected), to);
                CFRelease(proto);
            }
            if (service) CFRelease(service);
            if (to) SCPreferencesUnlock(prefs);
        }
        if (prefs) CFRelease(prefs);
        if (auth) AuthorizationFree(auth, kAuthorizationFlagDefaults);
        return result;
    }
}
