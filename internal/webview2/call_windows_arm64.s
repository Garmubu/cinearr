#include "textflag.h"

// doubleCall(object, bits, method): goes on to method(object, double).
TEXT doubleCall<>(SB),NOSPLIT|NOFRAME,$0-0
	FMOVD	R1, F0
	JMP	(R2)

DATA	·doubleCall(SB)/8, $doubleCall<>(SB)
GLOBL	·doubleCall(SB), RODATA, $8
