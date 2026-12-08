//go:build darwin

#import <Cocoa/Cocoa.h>
#import <UserNotifications/UserNotifications.h>
#import <dispatch/dispatch.h>
#include <stdlib.h>
#include <string.h>
#include "member_notifications_darwin.h"

// 复用 Wails 的通知 delegate，保留成员动作回调；仅补齐其发送接口缺少的静音选项。
char *easyshare_member_notification(const char *payload, int sound) {
  @autoreleasepool {
    if (@available(macOS 10.14, *)) {
      if (!payload) return strdup("通知内容为空");
      NSData *data = [[NSString stringWithUTF8String:payload] dataUsingEncoding:NSUTF8StringEncoding];
      NSError *parseError = nil;
      NSDictionary *options = [NSJSONSerialization JSONObjectWithData:data options:0 error:&parseError];
      if (parseError || ![options isKindOfClass:NSDictionary.class]) return strdup("通知内容无效");
      NSString *identifier = options[@"id"];
      NSString *title = options[@"title"];
      NSString *body = options[@"body"];
      NSString *category = options[@"categoryId"];
      NSDictionary *info = options[@"data"];
      if (![identifier isKindOfClass:NSString.class] || !identifier.length || ![title isKindOfClass:NSString.class] || ![body isKindOfClass:NSString.class]) return strdup("通知字段无效");

      UNMutableNotificationContent *content = [[[UNMutableNotificationContent alloc] init] autorelease];
      content.title = title;
      content.body = body;
      content.sound = sound ? [UNNotificationSound defaultSound] : nil;
      if ([category isKindOfClass:NSString.class]) content.categoryIdentifier = category;
      if ([info isKindOfClass:NSDictionary.class]) content.userInfo = info;
      UNNotificationRequest *request = [UNNotificationRequest requestWithIdentifier:identifier content:content trigger:nil];

      NSMutableDictionary *result = [[NSMutableDictionary alloc] init];
      dispatch_semaphore_t finished = dispatch_semaphore_create(0);
      dispatch_retain(finished);
      [[UNUserNotificationCenter currentNotificationCenter] addNotificationRequest:request withCompletionHandler:^(NSError *error) {
        @autoreleasepool {
          if (error) {
            @synchronized(result) { result[@"error"] = error.localizedDescription; }
          }
          dispatch_semaphore_signal(finished);
          dispatch_release(finished);
        }
      }];
      long timedOut = dispatch_semaphore_wait(finished, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
      char *failure = NULL;
      @synchronized(result) {
        if (timedOut) failure = strdup("发送桌面提醒超时");
        else if (result[@"error"]) failure = strdup([result[@"error"] UTF8String]);
      }
      [result release];
      dispatch_release(finished);
      return failure;
    }
    return strdup("当前系统不支持桌面消息提醒");
  }
}
