#include <stdint.h>
#include <stdlib.h>
typedef int (*FCSigner)(uintptr_t context,const uint8_t *msg,int count,uint8_t *sig,int capacity);
uintptr_t FCNew(const char*,const char*,const uint8_t*,int,uintptr_t,FCSigner);
char *FCInvoke(uintptr_t,const char*,const char*);
char *FCTools(uintptr_t);
char *FCSession(uintptr_t);
char *FCRemote(uintptr_t);
int64_t FCRevision(uintptr_t);
void FCObserveRemote(uintptr_t,const char*);
int FCWrite(uintptr_t,const uint8_t*,int);
int FCRead(uintptr_t,uint8_t*,int);
int FCTryRead(uintptr_t,uint8_t*,int);
void FCStop(uintptr_t);
void FCClose(uintptr_t);
