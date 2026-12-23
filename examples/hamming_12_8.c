// Standard (12, 8) Hamming encoder, fault injector, decoder, and auto-corrector in C for TD-CMA!

const uint8_t PAR_TBL[] = {
    0xF0, 0x08,
    0x8E, 0x04,
    0x6D, 0x02,
    0x5B, 0x01,
    0x00
};

const uint8_t BIT_TBL[] = {
    0x00, 0x01,  // Pos 1
    0x00, 0x02,  // Pos 2
    0x01, 0x00,  // Pos 3
    0x00, 0x04,  // Pos 4
    0x02, 0x00,  // Pos 5 (D1)
    0x04, 0x00,  // Pos 6
    0x08, 0x00,  // Pos 7
    0x00, 0x08,  // Pos 8
    0x10, 0x00,  // Pos 9
    0x20, 0x00,  // Pos 10
    0x40, 0x00,  // Pos 11
    0x80, 0x00   // Pos 12
};

uint8_t orig_d;
uint8_t data_b;
uint8_t par_b;
uint8_t enc_p;
uint8_t err_pos = 0x05;
uint8_t corr_d;
uint8_t corr_p;
uint8_t synd;
uint8_t recov_d;
uint8_t flip_pos;

void calc_synd(void) {
    uint8_t idx = 0;
    uint8_t m;
    uint8_t acc;
    synd = 0;
    while (1) {
        m = PAR_TBL[idx];
        if (m == 0) {
            break;
        }
        acc = data_b & m;
        idx++;
        acc ^= par_b & PAR_TBL[idx];
        idx++;
        acc ^= ror8(acc, 4);
        acc ^= ror8(acc, 2);
        acc ^= ror8(acc, 1);
        acc &= 1;
        synd = (synd << 1) | acc;
    }
}

void flip_bit(void) {
    uint8_t off = (flip_pos - 1) << 1;
    data_b ^= BIT_TBL[off];
    off++;
    par_b ^= BIT_TBL[off];
}

void main(void) {
    orig_d = io_in(0x00);
    data_b = orig_d;
    par_b = 0;

    calc_synd();
    par_b = synd;
    enc_p = synd;
    io_out(0x40, enc_p);

    if (err_pos != 0) {
        flip_pos = err_pos;
        flip_bit();
    }
    corr_d = data_b;
    corr_p = par_b;

    calc_synd();
    io_out(0x41, synd);

    if (synd != 0) {
        flip_pos = synd;
        flip_bit();
    }
    recov_d = data_b;
    io_out(0x40, recov_d);
    halt();
}
