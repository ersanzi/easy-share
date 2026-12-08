//go:build darwin

// 非激活 NSPanel 与系统文件拖放。监听只观察鼠标，不注入或替换源应用。
#import <Cocoa/Cocoa.h>
#import <stdlib.h>
#import <math.h>
#import "member_quicksend_darwin.h"

@interface ESMemberPanel : NSPanel
@end
@implementation ESMemberPanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface ESMemberRing : NSView <NSDraggingDestination>
@property(copy) NSDictionary *config;
@property(assign) NSInteger page;
@property(assign) NSInteger hovered;
- (NSArray *)pageMembers;
- (NSInteger)memberAt:(NSPoint)point;
@end
static ESMemberPanel *memberPanel;
static ESMemberRing *memberRing;
static id memberGlobalMonitor, memberLocalMonitor;
static BOOL memberPressed, memberShown, memberCancelled;
static NSPoint memberStart;

static NSColor *memberColor(NSString *role) {
  NSString *value=memberRing.config[@"palette"][role];
  if (![value isKindOfClass:NSString.class] || value.length!=7) return NSColor.labelColor;
  unsigned int hex=0;[[NSScanner scannerWithString:[value substringFromIndex:1]] scanHexInt:&hex];
  return [NSColor colorWithSRGBRed:((hex>>16)&255)/255.0 green:((hex>>8)&255)/255.0 blue:(hex&255)/255.0 alpha:1];
}
static void memberText(NSString *text,NSRect rect,CGFloat size,NSColor *color) {
  NSMutableParagraphStyle *style=[[NSMutableParagraphStyle alloc] init];style.alignment=NSTextAlignmentCenter;style.lineBreakMode=NSLineBreakByTruncatingTail;
  [text drawInRect:rect withAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:size],NSForegroundColorAttributeName:color,NSParagraphStyleAttributeName:style}];
}
static void memberBubble(NSRect rect,CGFloat radius,NSColor *fill) {
  NSShadow *shadow=[[NSShadow alloc] init];shadow.shadowColor=[memberColor(@"ink") colorWithAlphaComponent:0.12];shadow.shadowBlurRadius=6;shadow.shadowOffset=NSMakeSize(0,-1);
  [NSGraphicsContext saveGraphicsState];[shadow set];[fill setFill];[[NSBezierPath bezierPathWithRoundedRect:rect xRadius:radius yRadius:radius] fill];[NSGraphicsContext restoreGraphicsState];
}
static void memberHide(void){[memberPanel orderOut:nil];memberShown=NO;memberRing.hovered=-1;}
static BOOL memberModifier(NSEvent *event){
  NSString *key=memberRing.config[@"settings"][@"shortcut"];NSEventModifierFlags flags=event.modifierFlags;
  if([key isEqual:@"Ctrl"])return (flags&NSEventModifierFlagControl)!=0;
  if([key isEqual:@"Shift"])return (flags&NSEventModifierFlagShift)!=0;
  if([key isEqual:@"Command"])return (flags&NSEventModifierFlagCommand)!=0;
  return (flags&NSEventModifierFlagOption)!=0;
}
static void memberShow(NSPoint point){
  NSScreen *screen=NSScreen.mainScreen;for(NSScreen *candidate in NSScreen.screens)if(NSPointInRect(point,candidate.frame)){screen=candidate;break;}
  NSRect work=screen.visibleFrame,frame=NSMakeRect(point.x-190,point.y-190,380,380);
  frame.origin.x=MAX(NSMinX(work),MIN(frame.origin.x,NSMaxX(work)-frame.size.width));frame.origin.y=MAX(NSMinY(work),MIN(frame.origin.y,NSMaxY(work)-frame.size.height));
  [memberPanel setFrame:frame display:YES];memberRing.page=0;memberRing.hovered=-1;[memberRing setNeedsDisplay:YES];[memberPanel orderFrontRegardless];memberShown=YES;
}
static void memberObserve(NSEvent *event){
  if(![memberRing.config[@"settings"][@"quickSend"] boolValue]||[memberRing.config[@"members"] count]==0){if(memberShown)memberHide();return;}
  if(event.type==NSEventTypeLeftMouseDown){memberPressed=YES;memberCancelled=NO;memberStart=NSEvent.mouseLocation;}
  if(event.type==NSEventTypeLeftMouseDragged&&!memberCancelled){NSPoint point=NSEvent.mouseLocation;if(!memberPressed){memberPressed=YES;memberStart=point;}if(!memberShown&&memberModifier(event)&&(fabs(point.x-memberStart.x)>=8||fabs(point.y-memberStart.y)>=8))memberShow(point);}
  if(event.type==NSEventTypeLeftMouseUp){memberPressed=NO;memberCancelled=NO;if(memberShown)dispatch_after(dispatch_time(DISPATCH_TIME_NOW,350*NSEC_PER_MSEC),dispatch_get_main_queue(),^{if(!memberPressed)memberHide();});}
  if(event.type==NSEventTypeKeyDown&&memberShown){if(event.keyCode==53){memberCancelled=YES;memberHide();}else if(event.keyCode==48){memberRing.page++;[memberRing setNeedsDisplay:YES];}}
}

@implementation ESMemberRing
- (BOOL)isFlipped{return YES;}
- (NSArray *)pageMembers{
  NSArray *all=self.config[@"members"];if(![all isKindOfClass:NSArray.class]||all.count==0)return @[];
  NSInteger pages=(all.count+5)/6;self.page=(self.page%pages+pages)%pages;NSUInteger start=self.page*6;return [all subarrayWithRange:NSMakeRange(start,MIN(6,all.count-start))];
}
- (NSPoint)centerAt:(NSInteger)index count:(NSInteger)count{double angle=-M_PI_2+index*M_PI*2/MAX(count,1);return NSMakePoint(NSMidX(self.bounds)+cos(angle)*119,NSMidY(self.bounds)+sin(angle)*113);}
- (NSInteger)memberAt:(NSPoint)point{NSArray *list=[self pageMembers];for(NSInteger i=0;i<list.count;i++){NSPoint center=[self centerAt:i count:list.count];if(fabs(point.x-center.x)<42&&fabs(point.y-center.y)<44)return i;}return -1;}
- (void)drawRect:(NSRect)dirtyRect{
  [super drawRect:dirtyRect];NSColor *surface=memberColor(@"surface"),*ink=memberColor(@"ink"),*brand=memberColor(@"brand");NSRect center=NSMakeRect(NSMidX(self.bounds)-48,NSMidY(self.bounds)-48,96,96);
  memberBubble(center,12,surface);memberText(@"⇩",NSMakeRect(center.origin.x,center.origin.y+7,96,28),24,brand);memberText(@"拖到头像",NSMakeRect(center.origin.x,center.origin.y+40,96,19),13,ink);memberText(@"松手发送",NSMakeRect(center.origin.x,center.origin.y+62,96,18),11,memberColor(@"muted"));
  NSArray *list=[self pageMembers];for(NSInteger i=0;i<list.count;i++){NSDictionary *member=list[i];NSString *name=member[@"nickName"];if(name.length==0)name=member[@"userName"];NSPoint point=[self centerAt:i count:list.count];NSRect avatar=NSMakeRect(point.x-26,point.y-29,52,52);memberBubble(avatar,26,i==self.hovered?brand:surface);NSString *initial=name.length?[name substringWithRange:[name rangeOfComposedCharacterSequenceAtIndex:0]]:@"?";memberText(initial,NSMakeRect(avatar.origin.x,avatar.origin.y+11,52,30),22,i==self.hovered?surface:brand);NSRect label=NSMakeRect(point.x-42,point.y+27,84,23);memberBubble(label,5,surface);memberText(name,NSInsetRect(label,4,3),12,ink);}
  NSString *hint=[NSString stringWithFormat:@"拖到头像松手 · %ld/%ld",(long)self.page+1,(long)MAX(1,([self.config[@"members"] count]+5)/6)];NSRect footer=NSMakeRect(70,350,240,22);memberBubble(footer,6,surface);memberText(hint,NSInsetRect(footer,4,3),11,memberColor(@"muted"));
}
- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender{return [self draggingUpdated:sender];}
- (NSDragOperation)draggingUpdated:(id<NSDraggingInfo>)sender{self.hovered=[self memberAt:[self convertPoint:sender.draggingLocation fromView:nil]];[self setNeedsDisplay:YES];return self.hovered>=0?NSDragOperationCopy:NSDragOperationNone;}
- (void)draggingExited:(id<NSDraggingInfo>)sender{self.hovered=-1;[self setNeedsDisplay:YES];}
- (BOOL)prepareForDragOperation:(id<NSDraggingInfo>)sender{return [self memberAt:[self convertPoint:sender.draggingLocation fromView:nil]]>=0;}
- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender{
  NSInteger index=[self memberAt:[self convertPoint:sender.draggingLocation fromView:nil]];NSArray *list=[self pageMembers];if(index<0||index>=list.count)return NO;
  NSArray *urls=[sender.draggingPasteboard readObjectsForClasses:@[NSURL.class] options:@{NSPasteboardURLReadingFileURLsOnlyKey:@YES}];NSMutableArray *paths=[NSMutableArray array];for(NSURL *url in urls)if(url.isFileURL&&url.path.length)[paths addObject:url.path];if(paths.count==0||paths.count>100)return NO;
  NSData *json=[NSJSONSerialization dataWithJSONObject:@{@"recipient":list[index][@"userId"],@"paths":paths,@"epoch":self.config[@"epoch"]?:@0} options:0 error:nil];if(!json)return NO;NSString *string=[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];char *text=strdup(string.UTF8String);easyshareMemberDrop(text);free(text);memberHide();return YES;
}
- (void)scrollWheel:(NSEvent *)event{if(fabs(event.scrollingDeltaY)>1){self.page+=event.scrollingDeltaY>0?1:-1;[self setNeedsDisplay:YES];}}
@end

void easyshare_member_start(void){dispatch_async(dispatch_get_main_queue(),^{
  if(memberPanel)return;memberPanel=[[ESMemberPanel alloc] initWithContentRect:NSMakeRect(0,0,380,380) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];memberPanel.opaque=NO;memberPanel.backgroundColor=NSColor.clearColor;memberPanel.hasShadow=NO;memberPanel.hidesOnDeactivate=NO;memberPanel.level=NSFloatingWindowLevel+2;memberPanel.collectionBehavior=NSWindowCollectionBehaviorCanJoinAllSpaces|NSWindowCollectionBehaviorFullScreenAuxiliary;
  memberRing=[[ESMemberRing alloc] initWithFrame:NSMakeRect(0,0,380,380)];memberRing.hovered=-1;memberRing.config=@{};[memberRing registerForDraggedTypes:@[NSPasteboardTypeFileURL]];memberPanel.contentView=memberRing;
  NSEventMask mask=NSEventMaskLeftMouseDown|NSEventMaskLeftMouseDragged|NSEventMaskLeftMouseUp|NSEventMaskKeyDown;memberGlobalMonitor=[NSEvent addGlobalMonitorForEventsMatchingMask:mask handler:^(NSEvent *event){memberObserve(event);}];memberLocalMonitor=[NSEvent addLocalMonitorForEventsMatchingMask:mask handler:^NSEvent *(NSEvent *event){memberObserve(event);return event;}];
});}
void easyshare_member_config(const char *json){NSData *data=[[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding];NSDictionary *config=[NSJSONSerialization JSONObjectWithData:data options:0 error:nil];dispatch_async(dispatch_get_main_queue(),^{if(!memberRing)return;if(memberShown&&![config[@"epoch"] isEqual:memberRing.config[@"epoch"]]){memberCancelled=YES;memberHide();}memberRing.config=config?:@{};if(![config[@"settings"][@"quickSend"] boolValue])memberHide();[memberRing setNeedsDisplay:YES];});}
void easyshare_member_stop(void){dispatch_async(dispatch_get_main_queue(),^{if(memberGlobalMonitor)[NSEvent removeMonitor:memberGlobalMonitor];if(memberLocalMonitor)[NSEvent removeMonitor:memberLocalMonitor];memberGlobalMonitor=nil;memberLocalMonitor=nil;memberHide();[memberPanel close];memberPanel=nil;memberRing=nil;memberPressed=NO;});}
void easyshare_member_sound(void){dispatch_async(dispatch_get_main_queue(),^{[[NSSound soundNamed:@"Glass"] play];});}
