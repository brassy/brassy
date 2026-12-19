package nowplaying

// The Objective-C lives in a preamble rather than a .m file: Go adds -lobjc for
// each package with .m files, and Wails already has some, so ld warns of a duplicate.

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#import <AppKit/AppKit.h>
#import <MediaPlayer/MediaPlayer.h>

extern int npCommand(int code, double position);

// State below is touched on the main queue only.
static BOOL closed;
static NSDictionary *info;
static MPMediaItemArtwork *artwork;

static MPRemoteCommandHandlerStatus forward(int code, double position) {
	return npCommand(code, position) ? MPRemoteCommandHandlerStatusSuccess
	                                 : MPRemoteCommandHandlerStatusNoActionableNowPlayingItem;
}

static NSArray<MPRemoteCommand *> *handled(void) {
	MPRemoteCommandCenter *cc = [MPRemoteCommandCenter sharedCommandCenter];
	return @[
		cc.togglePlayPauseCommand, cc.playCommand, cc.pauseCommand, cc.nextTrackCommand,
		cc.previousTrackCommand, cc.changePlaybackPositionCommand
	];
}

static void publish(void) {
	MPNowPlayingInfoCenter *center = [MPNowPlayingInfoCenter defaultCenter];
	if (info == nil) {
		center.nowPlayingInfo = nil;
		center.playbackState = MPNowPlayingPlaybackStateStopped;
		return;
	}
	NSMutableDictionary *d = [info mutableCopy];
	if (artwork != nil) {
		d[MPMediaItemPropertyArtwork] = artwork;
	}
	center.nowPlayingInfo = d;
}

static void clear(void) {
	info = nil;
	artwork = nil;
	publish();
}

void npStart(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		MPRemoteCommandCenter *cc = [MPRemoteCommandCenter sharedCommandCenter];
		// The codes are indexes into commandNames in native_darwin.go.
		[cc.togglePlayPauseCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *e) {
			return forward(0, 0);
		}];
		[cc.playCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *e) {
			return forward(1, 0);
		}];
		[cc.pauseCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *e) {
			return forward(2, 0);
		}];
		[cc.nextTrackCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *e) {
			return forward(3, 0);
		}];
		[cc.previousTrackCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *e) {
			return forward(4, 0);
		}];
		[cc.changePlaybackPositionCommand addTargetWithHandler:^MPRemoteCommandHandlerStatus(MPRemoteCommandEvent *e) {
			return forward(5, ((MPChangePlaybackPositionCommandEvent *)e).positionTime);
		}];
		// Commands left enabled with no handler show as buttons that do nothing.
		for (MPRemoteCommand *c in @[
			     cc.skipForwardCommand, cc.skipBackwardCommand, cc.seekForwardCommand, cc.seekBackwardCommand,
			     cc.ratingCommand, cc.likeCommand, cc.dislikeCommand, cc.bookmarkCommand
		     ]) {
			c.enabled = NO;
		}
	});
}

void npSet(const char *title, const char *artist, const char *album, double duration, double elapsed,
           int playing, int canSeek, int disabled) {
	NSMutableDictionary *d = [NSMutableDictionary dictionary];
	d[MPMediaItemPropertyTitle] = [NSString stringWithUTF8String:title] ?: @"";
	d[MPMediaItemPropertyArtist] = [NSString stringWithUTF8String:artist] ?: @"";
	d[MPMediaItemPropertyAlbumTitle] = [NSString stringWithUTF8String:album] ?: @"";
	if (duration > 0) {
		d[MPMediaItemPropertyPlaybackDuration] = @(duration);
	}
	d[MPNowPlayingInfoPropertyElapsedPlaybackTime] = @(elapsed);
	d[MPNowPlayingInfoPropertyPlaybackRate] = @(playing ? 1.0 : 0.0);
	d[MPNowPlayingInfoPropertyMediaType] = @(MPNowPlayingInfoMediaTypeAudio);
	dispatch_async(dispatch_get_main_queue(), ^{
		if (closed) {
			return;
		}
		info = d;
		for (MPRemoteCommand *c in handled()) {
			c.enabled = !disabled;
		}
		[MPRemoteCommandCenter sharedCommandCenter].changePlaybackPositionCommand.enabled = !disabled && canSeek;
		publish();
		[MPNowPlayingInfoCenter defaultCenter].playbackState =
		    playing ? MPNowPlayingPlaybackStatePlaying : MPNowPlayingPlaybackStatePaused;
	});
}

void npSetArt(const void *img, int size) {
	NSData *data = img != NULL ? [NSData dataWithBytes:img length:(NSUInteger)size] : nil;
	dispatch_async(dispatch_get_main_queue(), ^{
		if (closed) {
			return;
		}
		NSImage *image = data != nil ? [[NSImage alloc] initWithData:data] : nil;
		artwork = image != nil ? [[MPMediaItemArtwork alloc] initWithBoundsSize:image.size
		                                                          requestHandler:^NSImage *(CGSize size) {
			                                                          return image;
		                                                          }]
		                       : nil;
		if (info != nil) {
			publish();
		}
	});
}

void npClear(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (!closed) {
			clear();
		}
	});
}

void npClose(void) {
	void (^stop)(void) = ^{
		if (closed) {
			return;
		}
		closed = YES;
		clear();
		for (MPRemoteCommand *c in handled()) {
			[c removeTarget:nil];
		}
	};
	// Wails calls OnShutdown on the main thread, and the process exits before an async block runs.
	if ([NSThread isMainThread]) {
		stop();
	} else {
		dispatch_async(dispatch_get_main_queue(), stop);
	}
}
*/
import "C"
